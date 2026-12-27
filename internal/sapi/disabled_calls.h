#ifndef CAIRO_DISABLED_CALLS_H
#define CAIRO_DISABLED_CALLS_H

#include "extension.h"

// What php.ini's disable_functions takes of the functions that Cairo's own
// PHP code calls: as a server starts, before any PHP code runs, the setting
// is handed to Go, which names each such function and who calls it
// (disabled_calls.go). disabled_calls.go adds it to the SAPI module.
extern const cairo_extension cairo_disabled_calls;

#endif
