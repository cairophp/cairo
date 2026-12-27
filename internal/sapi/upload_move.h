#ifndef CAIRO_UPLOAD_MOVE_H
#define CAIRO_UPLOAD_MOVE_H

#include <stdbool.h>
#include <php.h>

// move_uploaded_file() for an upload that the HTTP server read: moves from
// to to and answers in return_value as PHP's function does. False where
// from is no such upload of the request that asks, and nothing was done:
// the call is PHP's own function's then.
bool cairo_upload_move(zend_string *from, zend_string *to, zval *return_value);

// move_uploaded_file() for an upload that PHP read itself (a script that is
// served in C): PHP's function by its own steps, but for the umask, which
// PHP reads by setting another for a moment.
void cairo_upload_move_own(zend_string *from, zend_string *to, zval *return_value);

#endif
