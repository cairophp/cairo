#ifndef CAIRO_REQUEST_STATE_H
#define CAIRO_REQUEST_STATE_H

#include "extension.h"

// What PHP keeps for a request. Under PHP-FPM that ends with the request,
// because the request is a PHP request. In fiber and isolated mode one PHP
// request serves all of a thread's requests, so it would be where the next
// visitor starts: in the session of the one before, under its time limit.
//
// A session is written before the answer of its request goes, in every mode
// that has one: a visitor who has the answer may ask again at once.
//
// An isolated thread ends PHP's session after each request and begins it
// for the next, as the session extension ends and begins a PHP request,
// and unseeds the random generators, as PHP does. A save handler stays the
// thread's: the code that sets it runs once there. A thread whose requests
// run side by side has no moment for any of that: there each request has a
// session of its own (fiber_session.c), with the save handler that the
// thread set before its first request, or the request itself.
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

// The least time that saving a session gets, whatever became of its
// request (Session::SAVE_SECONDS in php/request_state.php).
#define CAIRO_SESSION_SAVE_NS (5 * INT64_C(1000000000))

// Whether the PHP request has PHP's session open.
bool cairo_session_is_open(void);

// Writes and closes the session that the PHP request has open, as
// cairo_session_save() does, for a script that is served in C
// (plain_answer.c). What the save handler throws ends in PHP's fatal
// error: call it in a zend_try.
void cairo_session_save_now(void);

#endif
