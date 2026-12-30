#ifndef CAIRO_FIBER_SESSION_H
#define CAIRO_FIBER_SESSION_H

#include <php.h>
#include "extension.h"

extern const cairo_extension cairo_fiber_session;

// From now on each request of the calling thread has a session of its own.
// Before the thread takes requests. Nothing without the session extension.
void cairo_fiber_session_on(void);

// Whether a fiber other than the calling one is in the middle of one of
// PHP's session functions, for the running request.
bool cairo_fiber_session_busy(void);

// Whether the running request has chosen a save handler of its own.
bool cairo_fiber_session_handled(void);

// The wait of the calling fiber for the lock on fd ended without it. PHP's
// session module does not look at that and goes on to read the file, beside
// the request that writes it: it finds an empty one there from now on.
void cairo_fiber_session_unlocked(int fd);

// session_start() is back. opened: a session was open before it already.
void cairo_fiber_session_started(bool opened);

#endif
