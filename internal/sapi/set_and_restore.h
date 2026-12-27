#ifndef CAIRO_SET_AND_RESTORE_H
#define CAIRO_SET_AND_RESTORE_H

#include "../core/extension.h"

// The functions that set something of the thread's which code sets and then
// puts back: a fiber that called one keeps its turn until it waits.
extern const cairo_extension cairo_set_and_restore;

#endif
