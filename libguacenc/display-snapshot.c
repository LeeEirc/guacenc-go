#include "display-snapshot.h"
#include <guacamole/mem.h>
#include <string.h>

typedef struct {
    size_t limit;
    size_t used;
} snapshot_size;

static bool reserve(snapshot_size* size, size_t bytes) {
    if (bytes > size->limit - size->used)
        return false;
    size->used += bytes;
    return true;
}

/* Only logical pixels and unfinished paths survive a presentation. Composite
 * frames are scratch surfaces rebuilt by guacenc_display_flatten(). */
static bool copy_buffer(guacenc_buffer* dst, const guacenc_buffer* src, snapshot_size* size) {
    if (!dst)
        return false;
    size_t pixels = (size_t) src->stride * src->height;
    /* Allow for the surface, Cairo context and buffer in addition to pixels. */
    if (!reserve(size, 1024) || !reserve(size, pixels))
        return false;
    dst->autosize = src->autosize;
    if (guacenc_buffer_resize(dst, src->width, src->height))
        return false;
    if (!src->surface)
        return true;
    if (!dst->image || cairo_status(dst->cairo) != CAIRO_STATUS_SUCCESS)
        return false;
    cairo_surface_flush(src->surface);
    cairo_surface_flush(dst->surface);
    memcpy(dst->image, src->image, pixels);
    cairo_surface_mark_dirty(dst->surface);
    if (cairo_has_current_point(src->cairo)) {
        cairo_path_t* path = cairo_copy_path(src->cairo);
        size_t length = (size_t) path->num_data * sizeof(cairo_path_data_t);
        bool fits = path->status == CAIRO_STATUS_SUCCESS && reserve(size, length);
        if (fits)
            cairo_append_path(dst->cairo, path);
        cairo_path_destroy(path);
        if (!fits)
            return false;
    }
    return cairo_status(dst->cairo) == CAIRO_STATUS_SUCCESS;
}

/* A presentation can split a multi-blob image. Retain the received prefix
 * and its decoder so a later end instruction draws the same image. */
static guacenc_image_stream* copy_stream(const guacenc_image_stream* src, snapshot_size* size) {
    size_t capacity = src->length ? src->length : 1;
    if (!reserve(size, sizeof(*src)) || !reserve(size, capacity))
        return NULL;
    guacenc_image_stream* dst = guac_mem_alloc(sizeof(*dst));
    if (!dst)
        return NULL;
    *dst = *src;
    dst->buffer = guac_mem_alloc(capacity);
    if (!dst->buffer) {
        guac_mem_free(dst);
        return NULL;
    }
    dst->max_length = capacity;
    if (src->length)
        memcpy(dst->buffer, src->buffer, src->length);
    return dst;
}

guacenc_display* display_snapshot_copy(const guacenc_display* src, size_t limit, size_t* bytes) {
    snapshot_size size = { .limit = limit };
    if (!reserve(&size, sizeof(*src)))
        return NULL;
    guacenc_display* dst = guacenc_display_alloc(NULL, NULL, 0, 0, 0);
    if (!dst)
        return NULL;
    dst->last_sync = src->last_sync;
    dst->cursor->x = src->cursor->x;
    dst->cursor->y = src->cursor->y;
    if (src->cursor->buffer->surface) {
        dst->cursor->hotspot_x = src->cursor->hotspot_x;
        dst->cursor->hotspot_y = src->cursor->hotspot_y;
    }
    if (!copy_buffer(dst->cursor->buffer, src->cursor->buffer, &size))
        goto fail;
    for (int i = 0; i < GUACENC_DISPLAY_MAX_LAYERS; i++) {
        const guacenc_layer* from = src->layers[i];
        if (!from)
            continue;
        guacenc_layer* to = guacenc_display_get_layer(dst, i);
        if (!to || !copy_buffer(to->buffer, from->buffer, &size))
            goto fail;
        to->parent_index = from->parent_index;
        to->x = from->x;
        to->y = from->y;
        to->z = from->z;
        to->opacity = from->opacity;
    }
    for (int i = 0; i < GUACENC_DISPLAY_MAX_BUFFERS; i++) {
        if (src->buffers[i] && !copy_buffer(guacenc_display_get_buffer(dst, -1 - i),
                    src->buffers[i], &size))
            goto fail;
    }
    for (int i = 0; i < GUACENC_DISPLAY_MAX_STREAMS; i++) {
        if (src->image_streams[i]) {
            dst->image_streams[i] = copy_stream(src->image_streams[i], &size);
            if (!dst->image_streams[i])
                goto fail;
        }
    }
    *bytes = size.used;
    return dst;

fail:
    guacenc_display_free(dst);
    return NULL;
}
