/* Expose the Darwin timespec fields when config.h also requests POSIX APIs. */
#if defined(__APPLE__) && !defined(_DARWIN_C_SOURCE)
#define _DARWIN_C_SOURCE 1
#endif

#include "recording-reader.h"
#include "parse.h"

#include <guacamole/error.h>
#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#ifdef _WIN32
#include <io.h>
#include <windows.h>
#else
#include <sys/stat.h>
#endif

bool recording_reader_file_id(const recording_reader* reader, recording_file_id* id) {
#ifdef _WIN32
    BY_HANDLE_FILE_INFORMATION info;
    if (!GetFileInformationByHandle((HANDLE) _get_osfhandle(reader->fd), &info))
        return false;
    *id = (recording_file_id){
        .device = info.dwVolumeSerialNumber,
        .file = ((uint64_t) info.nFileIndexHigh << 32) | info.nFileIndexLow,
        .size = ((uint64_t) info.nFileSizeHigh << 32) | info.nFileSizeLow,
        .modified = ((uint64_t) info.ftLastWriteTime.dwHighDateTime << 32)
                    | info.ftLastWriteTime.dwLowDateTime
    };
#else
    struct stat info;
    if (fstat(reader->fd, &info))
        return false;
#ifdef __APPLE__
    struct timespec modified = info.st_mtimespec;
#else
    struct timespec modified = info.st_mtim;
#endif
    *id = (recording_file_id){
        .device = info.st_dev, .file = info.st_ino, .size = info.st_size,
        .modified = modified.tv_sec, .modified_nsec = modified.tv_nsec
    };
#endif
    return true;
}

static int64_t recording_seek(int fd, int64_t offset, int whence) {
#ifdef _WIN32
    return _lseeki64(fd, offset, whence);
#else
    return lseek(fd, offset, whence);
#endif
}

bool recording_reader_init(recording_reader* reader, int fd, bool recover,
        const atomic_bool* cancelled) {
    reader->fd = fd;
    reader->recover = recover;
    reader->cancelled = cancelled;
    reader->socket = guac_socket_open(fd);
    if (!reader->socket) {
        close(fd);
        return false;
    }
    reader->parser = guac_parser_alloc();
    return reader->parser != NULL;
}

void recording_reader_close(recording_reader* reader) {
    if (reader->parser)
        guac_parser_free(reader->parser);
    if (reader->socket)
        guac_socket_free(reader->socket); /* Also closes the file. */
}

static bool interrupted(recording_reader* reader) {
    if (reader->cancelled && atomic_load_explicit(reader->cancelled, memory_order_relaxed)) {
        reader->error = "Reading cancelled";
        return true;
    }
    return false;
}

static bool seek_to(recording_reader* reader, int64_t position) {
    if (recording_seek(reader->fd, position, SEEK_SET) >= 0)
        return true;
    reader->error = strerror(errno);
    return false;
}

bool recording_reader_restart(recording_reader* reader, int64_t end) {
    if (!seek_to(reader, end))
        return false;
    guac_parser_free(reader->parser);
    reader->parser = guac_parser_alloc();
    if (!reader->parser) {
        reader->error = guac_status_string(guac_error);
        return false;
    }
    reader->end = reader->bytes_read = end;
    return true;
}

int recording_reader_timestamp(recording_reader* reader, int64_t* timestamp) {
    guac_parser* p = reader->parser;
    if (!strcmp(p->opcode, "sync")) {
        if (p->argc < 1) {
            reader->error = "Upstream handler failed for 'sync'";
            return -1;
        }
        *timestamp = guacenc_parse_timestamp(p->argv[0]);
        return 1;
    }
    if (!strcmp(p->opcode, "mouse")) {
        if (p->argc < 2) {
            reader->error = "Upstream handler failed for 'mouse'";
            return -1;
        }
        if (p->argc >= 4) {
            *timestamp = guacenc_parse_timestamp(p->argv[3]);
            return 1;
        }
    }
    return 0;
}

/* Return the boundary after the blob's base64 field, or -1 if the start of
 * the damaged instruction cannot be identified. Read raw bytes because the
 * upstream parser modifies field separators and may buffer later instructions. */
static int64_t find_blob_end(recording_reader* reader) {
    int64_t position = reader->end;
    if (!seek_to(reader, position))
        return -1;
    char data[4097];
    while (!interrupted(reader)) {
        size_t used = 0;
        while (used < sizeof(data) - 1) {
            ssize_t n = read(reader->fd, data + used, sizeof(data) - 1 - used);
            if (n < 0 && errno == EINTR)
                continue;
            if (n < 0) {
                reader->error = strerror(errno);
                return -1;
            }
            if (!n)
                break;
            used += n;
        }
        int i = 0;
        if (position == reader->end) {
            data[used] = '\0';
            char length[6], id[6];
            if (sscanf(data, "4.blob,%5[0-9].%5[0-9],%*[0-9].%n",
                        length, id, &i) != 2 || !i || (size_t) atoi(length) != strlen(id))
                return -1;
            reader->stream_index = atoi(id);
        }
        for (; (size_t) i < used; i++) {
            if (data[i] == ';')
                return position + i + 1;
            if (data[i] == ',' || data[i] == '.')
                return -1;
        }
        position += used;
        if (used < sizeof(data) - 1)
            return position; /* Truncated final blob. */
    }
    return -1;
}

/* A bad length can land exactly on another instruction's terminator. Accept
 * the earlier boundary only if every byte up to the declared boundary forms
 * complete instructions. A delimiter inside a field alone is insufficient. */
static bool framed_suffix(recording_reader* reader, int64_t start, int64_t end) {
    if (!seek_to(reader, start))
        return false;
    guac_parser* probe = guac_parser_alloc();
    if (!probe) {
        reader->error = guac_status_string(guac_error);
        return false;
    }
    int64_t position = start;
    while (position < end && !interrupted(reader)) {
        if (guac_parser_read(probe, reader->socket, -1)) {
            if (guac_error != GUAC_STATUS_PROTOCOL_ERROR && guac_error != GUAC_STATUS_CLOSED
                    && guac_error != GUAC_STATUS_NO_MEMORY)
                reader->error = guac_status_string(guac_error);
            break;
        }
        if (!*probe->opcode)
            break;
        int64_t offset = recording_seek(reader->fd, 0, SEEK_CUR);
        if (offset < 0) {
            reader->error = strerror(errno);
            break;
        }
        position = offset - guac_parser_length(probe);
    }
    guac_parser_free(probe);
    return position == end;
}

recording_event recording_reader_next(recording_reader* reader) {
    if (interrupted(reader))
        return RECORDING_ERROR;
    guac_parser* parser = reader->parser;
    bool parsed = guac_parser_read(parser, reader->socket, -1) == 0;
    guac_status status = guac_error;
    reader->bytes_read = recording_seek(reader->fd, 0, SEEK_CUR);
    if (reader->bytes_read < 0) {
        reader->error = strerror(errno);
        return RECORDING_ERROR;
    }
    int64_t parsed_end = reader->bytes_read - guac_parser_length(parser);
    if (parsed) {
        if (!reader->recover || strcmp(parser->opcode, "blob") != 0
                || parser->argc < 2 || !strchr(parser->argv[1], ';')) {
            reader->end = parsed_end;
            return RECORDING_INSTRUCTION;
        }
    }
    else {
        if (status == GUAC_STATUS_CLOSED && reader->bytes_read == reader->end)
            return RECORDING_EOF;
        if (!reader->recover || (status != GUAC_STATUS_PROTOCOL_ERROR && status != GUAC_STATUS_CLOSED)) {
            reader->error = status == GUAC_STATUS_CLOSED
                    ? "Recording ends with an incomplete Guacamole instruction" : guac_status_string(status);
            return RECORDING_ERROR;
        }
    }

    int64_t boundary = find_blob_end(reader);
    if (parsed && boundary >= 0 && !framed_suffix(reader, boundary, parsed_end))
        boundary = -1;
    if (reader->error)
        return RECORDING_ERROR;
    if (boundary < 0) {
        if (!seek_to(reader, reader->bytes_read))
            return RECORDING_ERROR;
        if (parsed) {
            /* The field itself is invalid. Keep its original framing. */
            reader->end = parsed_end;
            return RECORDING_INSTRUCTION;
        }
        if (status == GUAC_STATUS_CLOSED)
            return RECORDING_EOF; /* Keep completed presentations before a truncated tail. */
        reader->error = guac_status_string(status);
        return RECORDING_ERROR;
    }

    if (!recording_reader_restart(reader, boundary))
        return RECORDING_ERROR;
    return RECORDING_DAMAGED_BLOB;
}
