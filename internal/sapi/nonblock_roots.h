#ifndef CAIRO_NONBLOCK_ROOTS_H
#define CAIRO_NONBLOCK_ROOTS_H

#include <stdbool.h>

#include <php.h>

// One connection behind several objects (nonblock_roots.c): which
// connection, its root, a thing of a listed extension belongs to. Only for
// an entry with a gate for each connection whose library speaks the
// protocol itself; every other thing is its own root.

// The root of a thing (an object or a resource): itself, unless a call
// below said otherwise.
const void *nb_root_of(const void *thing);

// A function of such an entry is about to run: when it is a constructor,
// the new object belongs to the connection of the object it is made from,
// or to the one its name stands for.
void nb_root_born(const zend_execute_data *ex);

// The call returned made, and was on connection conn (NULL: on none): an
// object of the extension or a resource that it made is conn's, unless it
// belongs to a connection already.
void nb_root_made(const zend_execute_data *ex, const zval *made, const void *conn);

// A thing is gone.
void nb_root_forget(const void *thing);

void nb_roots_shutdown(void);      // the request shuts down
void nb_roots_request_end(void);   // the request's memory is gone

#endif
