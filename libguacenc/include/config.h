/* Features needed by the vendored renderer subset and Zig's target libc. */
#ifndef GUACENC_CONFIG_H
#define GUACENC_CONFIG_H
#ifndef _POSIX_C_SOURCE
#define _POSIX_C_SOURCE 200809L
#endif
#ifndef _DEFAULT_SOURCE
#define _DEFAULT_SOURCE 1
#endif
#define VERSION "1.6.0"
#define ENABLE_WEBP 1
#define HAVE_LIBPTHREAD 1
#define HAVE_CLOCK_GETTIME 1
#define HAVE_NANOSLEEP 1
#ifndef _WIN32
#define HAVE_POLL 1
#endif
#endif
