#ifndef CAIRO_DATADOG_H
#define CAIRO_DATADOG_H

#include "extension.h"

// Datadog's tracer where one PHP request serves all of a thread's requests
// (php/datadog.php): the settings the tracer needs there, set in C.
// datadog.go adds it to the SAPI module.
extern const cairo_extension cairo_datadog;

#endif
