#ifndef CAIRO_RACE_H
#define CAIRO_RACE_H

#include <stdbool.h>
#include <stdint.h>

#include "extension.h"

// The race detector (race.c), added by its Go file only when it is on.
extern const cairo_extension cairo_race;
// What Cairo's own PHP code calls of it, which is always there.
extern const cairo_extension cairo_race_handover;

// A line of the app's code, and the line that called the function it is in
// (caller is NULL when no code of the app did).
typedef struct {
	const char *file, *caller;
	uint32_t line, caller_line;
} cairo_race_spot;

enum {
	CAIRO_RACE_STALE,     // read, changed by another task, written without having been read again
	CAIRO_RACE_FOREIGN    // set by a request, set by another one, used by the first
};

// What goRaceFound() is told, for the length of the call. The three places
// are in the order they happened.
typedef struct {
	const char *cls, *property;
	const char *cls_file;   // where a class with no name is; NULL for any other
	uint32_t cls_line;
	int kind;
	bool object;    // of an object, not of a class
	bool nothing;   // the read of a CAIRO_RACE_STALE found no value yet
	cairo_race_spot first, between, last;
} cairo_race_found;

#endif
