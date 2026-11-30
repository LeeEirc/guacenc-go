/* Windows adapter for the vendored recording parser's descriptor wait hook.
 * Recordings are ordinary files, whose reads never need a socket readiness
 * wait. Winsock select()/WSAPoll() cannot be used with CRT file descriptors.
 * This file replaces upstream wait-fd.c only for the Windows target. */
#include "config.h"

#include <errno.h>
#include <io.h>
#include <windows.h>

int guac_wait_for_fd(int fd, int usec_timeout) {
    (void) usec_timeout;
    HANDLE handle = (HANDLE) _get_osfhandle(fd);
    if (handle == INVALID_HANDLE_VALUE) {
        errno = EBADF;
        return -1;
    }
    if (GetFileType(handle) != FILE_TYPE_DISK) {
        errno = EINVAL;
        return -1;
    }
    return 1;
}
