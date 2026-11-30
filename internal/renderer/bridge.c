#include "bridge.h"
#include <string.h>

extern int guacencGoFrame(uintptr_t handle, guacenc_frame* frame);

static int frame_callback(const guacenc_frame* frame, void* userdata) {
    return guacencGoFrame(*(uintptr_t*) userdata, (guacenc_frame*) frame);
}

int guacenc_go_render(const char* path, uintptr_t handle, int changed_only,
        int force, guacenc_render_control* control, guacenc_render_stats* stats,
        char* error, size_t error_size) {
    /* userdata points into this C stack frame, never into the Go heap. */
    return guacenc_render_file_controlled(path, frame_callback, &handle,
            changed_only, force, control, stats, error, error_size);
}

// The Cairo native format is 0xAARRGGBB.
// Restrict lets the optimizing compiler vectorize contiguous pixels.
void guacenc_display_rgba(uint8_t* restrict output, const uint8_t* restrict input,
        int width, int height, int stride) {
    for (int y = 0; y < height; ++y) {
        const uint8_t* row = input + (size_t)y * stride;
        for (int x = 0; x < width; ++x) {
            uint32_t pixel;
            memcpy(&pixel, row + (size_t)x * 4, sizeof(pixel));
            output[0] = pixel >> 16;
            output[1] = pixel >> 8;
            output[2] = pixel;
            output[3] = pixel >> 24;
            output += 4;
        }
    }
}
