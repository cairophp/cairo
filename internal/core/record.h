#ifndef CAIRO_RECORD_H
#define CAIRO_RECORD_H

#include <php.h>

// The names of the structs that Go's functions return (internal/wire's
// record.go), which cross to PHP as their values alone.

// Takes the names from Go, once, as PHP starts.
void cairo_records_startup(void);

// Makes out, whose old value is not looked at, an array with the names of a
// record in their order, each with null, for its reader to put the values in
// place: they are the elements of the array's data from the first on, with
// none between them unused. FAILURE for a number that no record has.
int cairo_record_new(uint32_t number, zval *out);

#endif
