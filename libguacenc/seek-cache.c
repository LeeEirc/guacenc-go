#include "seek-cache.h"
#include "display-snapshot.h"

#include <stdlib.h>
#include <string.h>

#define CACHE_BYTES (128U * 1024 * 1024)
#define MAX_POINTS 128
#define INITIAL_INTERVAL_MS 5000

typedef struct {
    guacenc_display* display;
    int64_t end;
    size_t bytes;
} checkpoint;

struct guacenc_seek_cache {
    recording_file_id file;
    int64_t origin;
    int64_t interval;
    int64_t last_attempt;
    size_t bytes;
    int count;
    checkpoint points[MAX_POINTS];
};

guacenc_seek_cache* guacenc_seek_cache_alloc(void) {
    guacenc_seek_cache* cache = calloc(1, sizeof(*cache));
    if (cache) {
        cache->origin = -1;
        cache->interval = INITIAL_INTERVAL_MS;
    }
    return cache;
}

int64_t guacenc_seek_cache_origin(const guacenc_seek_cache* cache) {
    return cache ? cache->origin : -1;
}

static void clear(guacenc_seek_cache* cache) {
    for (int i = 0; i < cache->count; i++)
        guacenc_display_free(cache->points[i].display);
    cache->origin = -1;
    cache->interval = INITIAL_INTERVAL_MS;
    cache->last_attempt = 0;
    cache->bytes = 0;
    cache->count = 0;
}

void guacenc_seek_cache_free(guacenc_seek_cache* cache) {
    if (cache) {
        clear(cache);
        free(cache);
    }
}

/* Thin evenly across the recording so a long session retains early seeks. */
static void thin(guacenc_seek_cache* cache) {
    int kept = 0;
    for (int i = 0; i < cache->count; i++) {
        checkpoint point = cache->points[i];
        if (i % 2)
            cache->points[kept++] = point;
        else {
            cache->bytes -= point.bytes;
            guacenc_display_free(point.display);
        }
    }
    cache->count = kept;
    if (cache->interval <= INT64_MAX / 2)
        cache->interval *= 2;
}

void seek_cache_record(guacenc_seek_cache* cache, guacenc_display* display, int64_t end) {
    if (!cache)
        return;
    if (cache->origin < 0)
        cache->origin = display->last_sync;
    if (display->last_sync - cache->origin < cache->interval
            || display->last_sync - cache->last_attempt < cache->interval)
        return;
    cache->last_attempt = display->last_sync;
    size_t bytes;
    guacenc_display* saved = display_snapshot_copy(display, CACHE_BYTES, &bytes);
    if (!saved)
        return;
    while (cache->count == MAX_POINTS || cache->bytes + bytes > CACHE_BYTES)
        thin(cache);
    cache->points[cache->count++] = (checkpoint){saved, end, bytes};
    cache->bytes += bytes;
}

static guacenc_display* restore(guacenc_seek_cache* cache, int64_t target, int64_t* end) {
    for (int i = cache->count - 1; i >= 0; i--) {
        checkpoint* point = &cache->points[i];
        if (point->display->last_sync <= target) {
            size_t bytes;
            guacenc_display* display = display_snapshot_copy(point->display, CACHE_BYTES, &bytes);
            if (display)
                *end = point->end;
            return display;
        }
    }
    return NULL;
}

/* Only size and dispose change whether layer zero has a canvas. Walk the
 * same framed input (including blob recovery) without decoding any images.
 * Stop on the first later sync: decreasing timestamps cannot supersede it. */
static bool find_floor(recording_reader* reader, int64_t target,
        int64_t last_sync, bool drawable, int64_t* floor) {
    int64_t start = reader->end;
    *floor = drawable ? last_sync : 0;
    recording_event event;
    while ((event = recording_reader_next(reader)) != RECORDING_EOF) {
        if (event == RECORDING_ERROR)
            return false;
        if (event != RECORDING_INSTRUCTION)
            continue;
        guac_parser* p = reader->parser;
        if (!strcmp(p->opcode, "size") && p->argc >= 3 && !atoi(p->argv[0]))
            drawable = atoi(p->argv[1]) > 0 && atoi(p->argv[2]) > 0;
        else if (!strcmp(p->opcode, "dispose") && p->argc && !atoi(p->argv[0]))
            drawable = false;
        else {
            int64_t timestamp;
            int timed = recording_reader_timestamp(reader, &timestamp);
            if (timed < 0)
                return false;
            if (!timed)
                continue;
            if (timestamp < last_sync)
                continue;
            if (timestamp > target)
                break;
            last_sync = timestamp;
            if (drawable)
                *floor = timestamp;
            if (drawable && timestamp == target)
                break;
        }
    }
    return recording_reader_restart(reader, start);
}

bool seek_cache_begin(guacenc_seek_cache* cache, int64_t relative_ms,
        recording_reader* reader, guacenc_display** display, int64_t* floor) {
    recording_file_id file = {0};
    if (!recording_reader_file_id(reader, &file) || memcmp(&cache->file, &file, sizeof(file))) {
        clear(cache);
        cache->file = file;
    }
    if (cache->origin < 0 || relative_ms <= 0)
        return true;
    int64_t target = relative_ms > INT64_MAX - cache->origin
            ? INT64_MAX : cache->origin + relative_ms;
    int64_t end = 0;
    *display = restore(cache, target, &end);
    if (*display && !recording_reader_restart(reader, end))
        return false;
    int64_t timestamp = *display ? (*display)->last_sync : 0;
    return timestamp == target || find_floor(reader, target, timestamp, *display != NULL, floor);
}
