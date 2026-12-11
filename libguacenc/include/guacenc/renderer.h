/* Public C ABI for rendering Guacamole recordings. */
#ifndef GUACENC_RENDERER_H
#define GUACENC_RENDERER_H
#include <stddef.h>
#include <stdint.h>

#if defined(__GNUC__)
#define GUACENC_API __attribute__((visibility("default")))
#else
#define GUACENC_API
#endif

#ifdef __cplusplus
extern "C" {
#endif

/* Native-endian 0xAARRGGBB words, with premultiplied alpha, as in Cairo.
 * On little-endian machines the bytes are B, G, R, A. */
#define GUACENC_PIXEL_ARGB32 1

typedef struct guacenc_frame {
    const unsigned char* data;
    size_t size;
    int width;
    int height;
    int stride;
    int pixel_format;
    int64_t timestamp;
    uint64_t input_offset;
} guacenc_frame;

typedef struct guacenc_render_stats {
    uint64_t frames;
    uint64_t bytes_read;
    int64_t first_timestamp;
    int64_t last_timestamp;
} guacenc_render_stats;

/* The frame and its pixels are borrowed until the callback returns.
 * Returning nonzero cancels rendering. Do not re-enter render_file from a
 * callback. Concurrent renders are serialized because upstream uses qsort
 * state shared between displays. Separate processes can render in parallel. */
typedef int (*guacenc_frame_callback)(const guacenc_frame* frame, void* userdata);

/* Render at the recording's own dimensions, without resizing or imposing a
 * video frame rate. changed_only emits changed sync frames and the final sync
 * when needed to preserve the recording's ending timestamp. force bypasses
 * the recording's advisory read lock. Returns zero on success. */
GUACENC_API int guacenc_render_file(const char* path,
        guacenc_frame_callback callback, void* userdata, int changed_only,
        int force, guacenc_render_stats* stats, char* error, size_t error_size);

/* Optional cancellation for callers which need to interrupt parsing even
 * between frames, or while waiting for another render. The caller owns the
 * control and must keep it alive until render_file_controlled returns and all
 * calls to cancel have finished. Cancellation is thread-safe. */
typedef struct guacenc_render_control guacenc_render_control;
/* Playback cache belongs to one player. Release it after rendering has stopped.
 * Read the origin from a frame callback or between renders. Seek offsets are
 * relative to the first drawable frame. */
typedef struct guacenc_seek_cache guacenc_seek_cache;
GUACENC_API guacenc_seek_cache* guacenc_seek_cache_alloc(void);
GUACENC_API void guacenc_seek_cache_free(guacenc_seek_cache* cache);
GUACENC_API int64_t guacenc_seek_cache_origin(const guacenc_seek_cache* cache);
GUACENC_API void guacenc_render_control_seek(guacenc_render_control* control,
        guacenc_seek_cache* cache, int64_t relative_ms);
GUACENC_API guacenc_render_control* guacenc_render_control_alloc(void);
/* Enable best-effort recovery of damaged image streams for playback.
 * Call before starting rendering or inspection with this control. */
GUACENC_API void guacenc_render_control_skip_damaged_images(guacenc_render_control* control);
GUACENC_API void guacenc_render_control_cancel(guacenc_render_control* control);
GUACENC_API void guacenc_render_control_free(guacenc_render_control* control);
GUACENC_API int guacenc_render_file_controlled(const char* path,
        guacenc_frame_callback callback, void* userdata, int changed_only,
        int force, guacenc_render_control* control, guacenc_render_stats* stats,
        char* error, size_t error_size);

/* Scan presentation timestamps using the upstream parser without decoding or
 * drawing. frames counts nondecreasing sync/timestamped mouse instructions,
 * including presentations before a drawable screen exists. This validates
 * protocol framing, not every instruction's arguments. It does not acquire
 * the rendering mutex. */
GUACENC_API int guacenc_inspect_file(const char* path, int force,
        guacenc_render_control* control, guacenc_render_stats* stats,
        char* error, size_t error_size);

/* Optional output helpers. Raw pixels remain the primary interface. */
GUACENC_API int guacenc_frame_write_png(const guacenc_frame* frame,
        const char* path, char* error, size_t error_size);
GUACENC_API int guacenc_frame_copy_rgba(const guacenc_frame* frame,
        unsigned char* destination, size_t size, char* error, size_t error_size);
GUACENC_API const char* guacenc_renderer_upstream_version(void);

#ifdef __cplusplus
}
#endif
#endif
