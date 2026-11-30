/* Output adapter for upstream guacenc. No FFmpeg types or headers are needed. */
#ifndef GUACENC_VIDEO_ADAPTER_H
#define GUACENC_VIDEO_ADAPTER_H
#include "buffer.h"
#include <guacamole/timestamp.h>

typedef struct guacenc_video guacenc_video;
guacenc_video* guacenc_video_alloc(const char* path, const char* codec,
        int width, int height, int bitrate);
int guacenc_video_advance_timeline(guacenc_video* output, guac_timestamp timestamp);
void guacenc_video_prepare_frame(guacenc_video* output, guacenc_buffer* buffer);
int guacenc_video_free(guacenc_video* output);
#endif
