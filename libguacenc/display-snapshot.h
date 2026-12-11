#ifndef GUACENC_DISPLAY_SNAPSHOT_H
#define GUACENC_DISPLAY_SNAPSHOT_H
#include "display.h"

/* Deep-copy logical drawing state within the supplied storage budget.
 * A snapshot can be copied again to resume rendering independently. */
guacenc_display* display_snapshot_copy(const guacenc_display* src, size_t limit, size_t* bytes);

#endif
