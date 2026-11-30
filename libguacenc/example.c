#include <guacenc/renderer.h>
#include <stdio.h>

static int on_frame(const guacenc_frame* frame, void* userdata) {
    (void) userdata;
    printf("%lld %dx%d stride=%d bytes=%zu\n",
        (long long) frame->timestamp, frame->width, frame->height,
        frame->stride, frame->size);
    return 0;
}

int main(int argc, char** argv) {
    if (argc != 2) {
        fprintf(stderr, "Usage: %s recording.guac\n", argv[0]);
        return 2;
    }
    guacenc_render_stats stats;
    char error[1024];
    if (guacenc_render_file(argv[1], on_frame, NULL, 1, 0, &stats, error, sizeof(error))) {
        fprintf(stderr, "%s\n", error);
        return 1;
    }
    return 0;
}
