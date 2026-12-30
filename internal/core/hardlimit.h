#ifndef CAIRO_HARDLIMIT_H
#define CAIRO_HARDLIMIT_H

#include <stdbool.h>

// PHP's hard memory limit on a thread of a server (hardlimit.c). The
// calling thread starts a PHP request of the server (true), or has ended
// its last one (false).
void cairo_hardlimit_request(bool on);

// A script that the hard limit may have ended is over, and its thread goes
// on: the next one that reaches the limit is reported again.
void cairo_hardlimit_reported(void);

// Once in a server, when PHP's modules have started: what PHP does before it
// exits there is left out where the process goes on.
void cairo_hardlimit_init(void);

#endif
