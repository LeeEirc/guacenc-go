#ifndef GUACENC_GO_BRIDGE_H
#define GUACENC_GO_BRIDGE_H
#include <guacenc/renderer.h>
#include <stdlib.h>

int guacenc_go_render(const char* path, uintptr_t handle, int changed_only,
        int force, guacenc_render_control* control, guacenc_render_stats* stats,
        char* error, size_t error_size);
void guacenc_display_rgba(uint8_t* output, const uint8_t* input, int width, int height, int stride);
#endif
