#ifndef CAIRO_NATIVE_DIRECT_H
#define CAIRO_NATIVE_DIRECT_H

#include "extension.h"

// A PHP function for each native function (Native\Geo\distance() for
// geo.distance); native_direct.go adds it to the SAPI module.
extern const cairo_extension cairo_native_direct;

#endif
