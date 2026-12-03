#ifndef CAIRO_REQUEST_STATE_H
#define CAIRO_REQUEST_STATE_H

#include "extension.h"

// What PHP keeps for a request. Under PHP-FPM that ends with the request,
// because the request is a PHP request. In fiber and isolated mode one PHP
// request serves all of a thread's requests, so it would be where the next
// visitor starts: in the session of the one before, under its time limit.
//
// An isolated thread ends PHP's session after each request and begins it
// for the next, as the session extension ends and begins a PHP request,
// and unseeds the random generators, as PHP does. A save handler stays the
// thread's: the code that sets it runs once there. A thread whose requests
// run side by side has no moment for any of that: there session_start()
// throws.
//
// Ini settings and the time zone are not taken back. On such a thread a
// file that is included once sets them once, for every request, as it
// fills a static: taking them back after the request that happened to
// include it would leave the later ones without.
//
// PHP's time limit (set_time_limit(), max_execution_time) ends the PHP
// request it was set in: it is refused wherever that is not the request's
// own, since it would end the thread in a later request. Requests have
// Cairo's deadline.
//
// request_state.go adds it to the SAPI module; php/request_state.php calls
// it from the scheduler.
extern const cairo_extension cairo_request_state;

#endif
