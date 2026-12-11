#ifndef GUACENC_SEEK_CACHE_H
#define GUACENC_SEEK_CACHE_H

#include "display.h"
#include "recording-reader.h"
#include <guacenc/renderer.h>

/* Called only for drawable presentations, with the offset after the instruction. */
void seek_cache_record(guacenc_seek_cache* cache, guacenc_display* display, int64_t end);
/* Position the reader and restore an independent mutable display when available.
 * The floor is the earliest presentation still needed to answer the seek. */
bool seek_cache_begin(guacenc_seek_cache* cache, int64_t relative_ms,
        recording_reader* reader, guacenc_display** display, int64_t* floor);

#endif
