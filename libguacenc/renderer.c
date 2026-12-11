#include "config.h"
#include "display.h"
#include "instructions.h"
#include "recording-reader.h"
#include "seek-cache.h"
#include "video.h"
#include "guacenc/renderer.h"

#include <cairo/cairo.h>
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <pthread.h>
#include <stdbool.h>
#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>
#ifdef _WIN32
#include <io.h>
#include <windows.h>
#endif

#ifdef _WIN32
/* Paths cross the C ABI as UTF-8; Windows CRT narrow paths use the active
 * code page instead. */
static wchar_t* wide_path(const char* path) {
    int length = MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, path, -1,
            NULL, 0);
    if (length == 0) {
        errno = EINVAL;
        return NULL;
    }
    wchar_t* result = malloc((size_t) length * sizeof(*result));
    if (result == NULL) {
        errno = ENOMEM;
        return NULL;
    }
    if (!MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, path, -1,
                result, length)) {
        free(result);
        errno = EINVAL;
        return NULL;
    }
    return result;
}

static cairo_status_t write_png_bytes(void* file, const unsigned char* bytes,
        unsigned int length) {
    return fwrite(bytes, 1, length, file) == length
        ? CAIRO_STATUS_SUCCESS : CAIRO_STATUS_WRITE_ERROR;
}
#endif

/* Text-mode reads translate CRLF/EOF on Windows; binary mode preserves the
 * recording bytes consumed by the upstream parser. */
static int open_recording(const char* path) {
#ifdef _WIN32
    wchar_t* converted = wide_path(path);
    if (converted == NULL)
        return -1;
    int fd = _wopen(converted, _O_RDONLY | _O_BINARY);
    free(converted);
    return fd;
#else
    return open(path, O_RDONLY);
#endif
}

/* Locks are released when the descriptor is closed. Windows byte-range locks
 * use the same shared-read/exclusive-write convention as the POSIX adapter. */
static int lock_recording(int fd) {
#ifdef _WIN32
    HANDLE handle = (HANDLE) _get_osfhandle(fd);
    OVERLAPPED range = {0};
    return LockFileEx(handle, LOCKFILE_FAIL_IMMEDIATELY, 0,
            MAXDWORD, MAXDWORD, &range) ? 0 : -1;
#else
    struct flock lock = {
        .l_type = F_RDLCK, .l_whence = SEEK_SET,
        .l_start = 0, .l_len = 0, .l_pid = getpid()
    };
    return fcntl(fd, F_SETLK, &lock);
#endif
}

struct guacenc_video {
    guacenc_frame_callback callback;
    void* userdata;
    guacenc_render_stats* stats;
    unsigned char* pending_data;
    size_t pending_capacity;
    guacenc_frame pending_frame;
    guac_timestamp timestamp;
    guac_timestamp last_emitted;
    uint64_t input_offset;
    int64_t instruction_end;
    int64_t seek_floor;
    guacenc_seek_cache* cache;
    bool changed_only;
    bool dirty;
    bool emitted;
    bool pending;
    bool failed;
};

static pthread_mutex_t render_mutex = PTHREAD_MUTEX_INITIALIZER;
static _Thread_local bool rendering;

struct guacenc_render_control {
    atomic_bool cancelled;
    bool skip_damaged_images;
    guacenc_seek_cache* cache;
    int64_t relative_ms;
};

guacenc_render_control* guacenc_render_control_alloc(void) {
    guacenc_render_control* control = calloc(1, sizeof(*control));
    if (control != NULL)
        atomic_init(&control->cancelled, false);
    return control;
}

void guacenc_render_control_skip_damaged_images(guacenc_render_control* control) {
    if (control)
        control->skip_damaged_images = true;
}

void guacenc_render_control_seek(guacenc_render_control* control,
        guacenc_seek_cache* cache, int64_t relative_ms) {
    control->cache = cache;
    control->relative_ms = relative_ms;
}

void guacenc_render_control_cancel(guacenc_render_control* control) {
    if (control != NULL)
        atomic_store_explicit(&control->cancelled, true, memory_order_relaxed);
}

void guacenc_render_control_free(guacenc_render_control* control) {
    free(control);
}

static bool cancelled(guacenc_render_control* control) {
    return control != NULL
        && atomic_load_explicit(&control->cancelled, memory_order_relaxed);
}

static bool valid_blob(const char* data) {
    size_t digits = strspn(data, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/");
    size_t padding = strspn(data + digits, "=");
    return !data[digits + padding] && digits % 4 != 1 && padding <= 2
            && (!padding || (digits + padding) % 4 == 0);
}

static bool index_in_range(const char* text, int min, int max, int* value) {
    char* tail;
    long index = strtol(text, &tail, 10);
    if (tail == text || *tail || index < min || index >= max)
        return false;
    *value = (int) index;
    return true;
}

/* Keep image-stream lifetime in the display. Strict and playback paths
 * close streams identically; only their treatment of damaged input differs. */
static int render_instruction(guacenc_display* display, guac_parser* parser, bool recover) {
    const char* op = parser->opcode;
    bool image = strcmp(op, "img") == 0;
    bool blob = strcmp(op, "blob") == 0;
    if (!image && !blob && strcmp(op, "end") != 0)
        return guacenc_handle_instruction(display, op, parser->argc, parser->argv);

    int index;
    if (!parser->argc || !index_in_range(parser->argv[0], 0, GUACENC_DISPLAY_MAX_STREAMS, &index))
        return !recover;
    guacenc_image_stream* stream = guacenc_display_get_image_stream(display, index);
    if (image) {
        if (stream && !recover)
            return 1; /* A new image would overwrite an unfinished one. */
        int layer;
        if (parser->argc < 6 || !index_in_range(parser->argv[2],
                    -GUACENC_DISPLAY_MAX_BUFFERS, GUACENC_DISPLAY_MAX_LAYERS, &layer)) {
            guacenc_display_free_image_stream(display, index);
            return !recover;
        }
        return guacenc_handle_img(display, parser->argc, parser->argv);
    }
    if (!stream)
        return !recover; /* Orphaned chunks, including non-image streams. */
    if (blob) {
        if (parser->argc == 2 && valid_blob(parser->argv[1]))
            return guacenc_handle_blob(display, parser->argc, parser->argv);
        guacenc_display_free_image_stream(display, index);
        return !recover;
    }
    guacenc_buffer* buffer = guacenc_display_get_related_buffer(display, stream->index);
    if (!buffer)
        return 1; /* A supported destination could not be allocated. */
    int result = guacenc_image_stream_end(stream, buffer);
    guacenc_display_free_image_stream(display, index);
    return !recover && result;
}

static int fail(char* error, size_t size, const char* message) {
    if (error != NULL && size > 0)
        snprintf(error, size, "%s", message);
    return 1;
}

static int open_reader(recording_reader* reader, const char* path, int force,
        guacenc_render_control* control, char* error, size_t error_size) {
    int fd = open_recording(path);
    if (fd < 0)
        return fail(error, error_size, strerror(errno));
    if (!force && lock_recording(fd) < 0) {
        close(fd);
        return fail(error, error_size, "Cannot lock recording for reading (it may still be in progress)");
    }
    if (!recording_reader_init(reader, fd, control && control->skip_damaged_images,
                control ? &control->cancelled : NULL))
        return fail(error, error_size, "Cannot allocate recording parser");
    return 0;
}

static void emit_frame(guacenc_video* output, const guacenc_frame* frame) {
    if (output->failed)
        return;
    if (output->callback(frame, output->userdata)) {
        output->failed = true;
        return;
    }
    if (output->stats->frames == 0)
        output->stats->first_timestamp = frame->timestamp;
    output->stats->frames++;
    output->last_emitted = frame->timestamp;
    output->emitted = true;
}

/* These four functions replace video.c. The upstream display and every
 * instruction handler are compiled unchanged against this output adapter. */
guacenc_video* guacenc_video_alloc(const char* path, const char* codec,
        int width, int height, int bitrate) {
    (void) path; (void) codec; (void) width; (void) height; (void) bitrate;
    guacenc_video* output = calloc(1, sizeof(*output));
    if (output != NULL)
        output->dirty = true;
    return output;
}

int guacenc_video_advance_timeline(guacenc_video* output, guac_timestamp timestamp) {
    output->timestamp = timestamp;
    return output->failed;
}

void guacenc_video_prepare_frame(guacenc_video* output, guacenc_buffer* buffer) {
    if (output->failed || buffer == NULL || buffer->surface == NULL)
        return;
    cairo_surface_flush(buffer->surface);
    if (cairo_surface_status(buffer->surface) != CAIRO_STATUS_SUCCESS) {
        output->failed = true;
        return;
    }
    guacenc_frame frame = {
        .data = buffer->image,
        .size = (size_t) buffer->stride * buffer->height,
        .width = buffer->width,
        .height = buffer->height,
        .stride = buffer->stride,
        .pixel_format = GUACENC_PIXEL_ARGB32,
        .timestamp = output->timestamp,
        .input_offset = output->input_offset
    };
    if (output->dirty || !output->changed_only) {
        output->pending = false;
        emit_frame(output, &frame);
    }
    else {
        /* Keep the final presented pixels independently of upstream layers.
         * A later dispose/resize may free them before end-of-recording. Only
         * the first of consecutive unchanged presentations needs a copy. */
        if (!output->pending) {
            if (frame.size > output->pending_capacity) {
                unsigned char* data = realloc(output->pending_data, frame.size);
                if (data == NULL) {
                    output->failed = true;
                    return;
                }
                output->pending_data = data;
                output->pending_capacity = frame.size;
            }
            memcpy(output->pending_data, frame.data, frame.size);
        }
        frame.data = output->pending_data;
        output->pending_frame = frame;
        output->pending = true;
    }
    output->dirty = false;
}

int guacenc_video_free(guacenc_video* output) {
    if (output == NULL)
        return 0;
    if (output->pending && output->pending_frame.timestamp > output->last_emitted)
        emit_frame(output, &output->pending_frame);
    int result = output->failed;
    free(output->pending_data);
    free(output);
    return result;
}

/* Frame presentation belongs to the output adapter. Timestamped mouse events
 * can present a frame before the recording has supplied a screen size. Do not
 * flatten an empty display: upstream cursor composition requires a canvas. */
int guacenc_display_sync(guacenc_display* display, guac_timestamp timestamp) {
    if (timestamp < display->last_sync)
        return 0; /* Upstream guacenc skips frames with decreasing timestamps. */
    display->last_sync = timestamp;
    guacenc_layer* layer = guacenc_display_get_layer(display, 0);
    if (layer == NULL)
        return 1;
    if (layer->buffer->surface == NULL) {
        display->output->pending = false;
        return 0;
    }
    seek_cache_record(display->output->cache, display, display->output->instruction_end);
    if (timestamp < display->output->seek_floor)
        return 0;
    if (guacenc_display_flatten(display)
            || guacenc_video_advance_timeline(display->output, timestamp))
        return 1;
    guacenc_video_prepare_frame(display->output, layer->frame);
    return 0;
}

int guacenc_render_file(const char* path, guacenc_frame_callback callback,
        void* userdata, int changed_only, int force, guacenc_render_stats* stats,
        char* error, size_t error_size) {
    return guacenc_render_file_controlled(path, callback, userdata, changed_only,
            force, NULL, stats, error, error_size);
}

int guacenc_render_file_controlled(const char* path,
        guacenc_frame_callback callback, void* userdata, int changed_only,
        int force, guacenc_render_control* control, guacenc_render_stats* stats,
        char* error, size_t error_size) {
    if (error != NULL && error_size > 0)
        error[0] = '\0';
    if (path == NULL || callback == NULL || stats == NULL)
        return fail(error, error_size, "A path, frame callback, and stats are required");
    if (rendering)
        return fail(error, error_size, "Rendering cannot be re-entered from a frame callback");

    memset(stats, 0, sizeof(*stats));
    if (control == NULL)
        pthread_mutex_lock(&render_mutex);
    else {
        int lock_result;
        while ((lock_result = pthread_mutex_trylock(&render_mutex)) == EBUSY) {
            if (cancelled(control))
                return fail(error, error_size, "Rendering cancelled");
            struct timespec delay = {.tv_sec = 0, .tv_nsec = 1000000};
            nanosleep(&delay, NULL);
        }
        if (lock_result != 0)
            return fail(error, error_size, "Cannot acquire renderer lock");
    }
    rendering = true;
    int result = 1;
    recording_reader reader = {0};
    guacenc_display* display = NULL;

    if (cancelled(control)) {
        fail(error, error_size, "Rendering cancelled");
        goto cleanup;
    }

    if (open_reader(&reader, path, force, control, error, error_size))
        goto cleanup;
    guacenc_seek_cache* cache = control ? control->cache : NULL;
    int64_t floor = 0;
    if (cache && !seek_cache_begin(cache, control->relative_ms, &reader, &display, &floor)) {
        fail(error, error_size, reader.error);
        goto cleanup;
    }
    int64_t end = reader.end;
    if (!display)
        display = guacenc_display_alloc(NULL, NULL, 0, 0, 0);
    if (!display) {
        fail(error, error_size, "Cannot allocate renderer display");
        goto cleanup;
    }
    display->output->callback = callback;
    display->output->userdata = userdata;
    display->output->stats = stats;
    display->output->changed_only = changed_only != 0;
    display->output->cache = cache;
    display->output->seek_floor = floor;
    if (end) {
        display->output->input_offset = display->output->instruction_end = end;
        if (guacenc_display_sync(display, display->last_sync) || display->output->failed) {
            fail(error, error_size, "Cannot present restored display");
            goto cleanup;
        }
    }
    recording_event event;
    while ((event = recording_reader_next(&reader)) != RECORDING_EOF) {
        if (event == RECORDING_ERROR) {
            fail(error, error_size, reader.error);
            goto cleanup;
        }
        if (event == RECORDING_DAMAGED_BLOB) {
            if (reader.stream_index < GUACENC_DISPLAY_MAX_STREAMS)
                guacenc_display_free_image_stream(display, reader.stream_index);
            continue;
        }
        guac_parser* parser = reader.parser;
        display->output->input_offset = reader.bytes_read;
        display->output->instruction_end = reader.end;
        if (strcmp(parser->opcode, "sync") != 0)
            display->output->dirty = true;
        if (render_instruction(display, parser, reader.recover)) {
            if (error != NULL && error_size > 0)
                snprintf(error, error_size, "Cannot render '%s' instruction", parser->opcode);
            goto cleanup;
        }
        if (display->output->failed) {
            fail(error, error_size, "Rendering cancelled by the frame callback or output failed");
            goto cleanup;
        }
    }

    if (!reader.recover) {
        for (int i = 0; i < GUACENC_DISPLAY_MAX_STREAMS; i++) {
            if (guacenc_display_get_image_stream(display, i)) {
                if (error && error_size)
                    snprintf(error, error_size, "Recording ends with unfinished image stream %d", i);
                goto cleanup;
            }
        }
    }
    result = 0;

cleanup:
    stats->bytes_read = reader.bytes_read;
    if (display)
        stats->last_timestamp = display->last_sync;
    recording_reader_close(&reader);
    if (display != NULL) {
        if (result != 0)
            display->output->failed = true;
        if (guacenc_display_free(display) && result == 0)
            result = fail(error, error_size, "Final frame output failed");
    }
    rendering = false;
    pthread_mutex_unlock(&render_mutex);
    return result;
}

static int valid_frame(const guacenc_frame* frame) {
    return frame != NULL && frame->data != NULL
        && frame->pixel_format == GUACENC_PIXEL_ARGB32
        && frame->width > 0 && frame->width <= INT_MAX / 4 && frame->height > 0
        && frame->stride >= frame->width * 4
        && (size_t) frame->height <= SIZE_MAX / (size_t) frame->stride
        && frame->size >= (size_t) frame->stride * frame->height;
}

int guacenc_inspect_file(const char* path, int force,
        guacenc_render_control* control, guacenc_render_stats* stats,
        char* error, size_t error_size) {
    if (error != NULL && error_size > 0)
        error[0] = '\0';
    if (path == NULL || stats == NULL)
        return fail(error, error_size, "A path and stats are required");
    memset(stats, 0, sizeof(*stats));
    int result = 1;
    recording_reader reader = {0};
    guac_timestamp last_timestamp = 0;
    if (open_reader(&reader, path, force, control, error, error_size))
        goto inspect_cleanup;
    recording_event event;
    while ((event = recording_reader_next(&reader)) != RECORDING_EOF) {
        if (event == RECORDING_ERROR) {
            fail(error, error_size, reader.error);
            goto inspect_cleanup;
        }
        if (event == RECORDING_DAMAGED_BLOB)
            continue;
        int64_t value;
        int timed = recording_reader_timestamp(&reader, &value);
        if (timed < 0) {
            fail(error, error_size, reader.error);
            goto inspect_cleanup;
        }
        if (timed && value >= last_timestamp) {
            if (stats->frames == 0)
                stats->first_timestamp = value;
            stats->frames++;
            stats->last_timestamp = last_timestamp = value;
        }
    }
    result = 0;

inspect_cleanup:
    stats->bytes_read = reader.bytes_read;
    recording_reader_close(&reader);
    return result;
}

int guacenc_frame_write_png(const guacenc_frame* frame, const char* path,
        char* error, size_t error_size) {
    if (!valid_frame(frame) || path == NULL)
        return fail(error, error_size, "Invalid frame or output path");
    cairo_surface_t* surface = cairo_image_surface_create_for_data(
        (unsigned char*) frame->data, CAIRO_FORMAT_ARGB32,
        frame->width, frame->height, frame->stride);
    cairo_status_t status = cairo_surface_status(surface);
    if (status == CAIRO_STATUS_SUCCESS) {
#ifdef _WIN32
        wchar_t* converted = wide_path(path);
        FILE* file = converted != NULL ? _wfopen(converted, L"wb") : NULL;
        free(converted);
        if (file == NULL)
            status = CAIRO_STATUS_WRITE_ERROR;
        else {
            status = cairo_surface_write_to_png_stream(surface, write_png_bytes, file);
            if (fclose(file) != 0 && status == CAIRO_STATUS_SUCCESS)
                status = CAIRO_STATUS_WRITE_ERROR;
        }
#else
        status = cairo_surface_write_to_png(surface, path);
#endif
    }
    cairo_surface_destroy(surface);
    if (status != CAIRO_STATUS_SUCCESS)
        return fail(error, error_size, cairo_status_to_string(status));
    return 0;
}

int guacenc_frame_copy_rgba(const guacenc_frame* frame, unsigned char* destination,
        size_t size, char* error, size_t error_size) {
    if (!valid_frame(frame) || destination == NULL
            || (size_t) frame->height > SIZE_MAX / ((size_t) frame->width * 4)
            || size < (size_t) frame->width * frame->height * 4)
        return fail(error, error_size, "Invalid frame or RGBA destination buffer");
    for (int y = 0; y < frame->height; y++) {
        const unsigned char* row = frame->data + (size_t) y * frame->stride;
        for (int x = 0; x < frame->width; x++) {
            uint32_t pixel;
            memcpy(&pixel, row + (size_t) x * 4, sizeof(pixel));
            unsigned int alpha = pixel >> 24;
            unsigned int red = (pixel >> 16) & 0xFF;
            unsigned int green = (pixel >> 8) & 0xFF;
            unsigned int blue = pixel & 0xFF;
            if (alpha > 0 && alpha < 255) {
                red = (red * 255 + alpha / 2) / alpha;
                green = (green * 255 + alpha / 2) / alpha;
                blue = (blue * 255 + alpha / 2) / alpha;
            }
            *(destination++) = red > 255 ? 255 : red;
            *(destination++) = green > 255 ? 255 : green;
            *(destination++) = blue > 255 ? 255 : blue;
            *(destination++) = alpha;
        }
    }
    return 0;
}

const char* guacenc_renderer_upstream_version(void) {
    return VERSION;
}
