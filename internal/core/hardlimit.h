#ifndef CAIRO_HARDLIMIT_H
#define CAIRO_HARDLIMIT_H

#include <stdbool.h>

// PHP's hard memory limit on a thread of a server (hardlimit.c). The
// calling thread starts a PHP request of the server (true), or has ended
// its last one (false).
void cairo_hardlimit_request(bool on);

#endif
