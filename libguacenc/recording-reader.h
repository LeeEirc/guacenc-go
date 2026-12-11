#ifndef GUACENC_RECORDING_READER_H
#define GUACENC_RECORDING_READER_H

#include <guacamole/parser.h>
#include <guacamole/socket.h>
#include <stdbool.h>
#include <stdatomic.h>
#include <stdint.h>

typedef enum {
    RECORDING_INSTRUCTION,
    RECORDING_DAMAGED_BLOB,
    RECORDING_EOF,
    RECORDING_ERROR
} recording_event;

typedef struct {
    guac_parser* parser;
    guac_socket* socket;
    int fd;
    bool recover;
    const atomic_bool* cancelled;
    int64_t end;        /* Offset just after the last instruction or skipped blob. */
    int64_t bytes_read; /* Includes upstream read-ahead, for progress reporting. */
    int stream_index;   /* Valid for RECORDING_DAMAGED_BLOB. */
    const char* error;  /* Valid for RECORDING_ERROR. */
} recording_reader;

/* Identity of the opened recording, including changes to its contents. */
typedef struct {
    uint64_t device, file, size, modified, modified_nsec;
} recording_file_id;

bool recording_reader_file_id(const recording_reader* reader, recording_file_id* id);
/* Takes ownership of fd. Close the reader even if initialization fails. */
bool recording_reader_init(recording_reader* reader, int fd, bool recover,
        const atomic_bool* cancelled);
recording_event recording_reader_next(recording_reader* reader);
bool recording_reader_restart(recording_reader* reader, int64_t end);
/* 1 for a presentation timestamp, 0 for other events, -1 for invalid arguments. */
int recording_reader_timestamp(recording_reader* reader, int64_t* timestamp);
void recording_reader_close(recording_reader* reader);

#endif
