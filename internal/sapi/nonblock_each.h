#ifndef CAIRO_NONBLOCK_EACH_H
#define CAIRO_NONBLOCK_EACH_H

#include <stdbool.h>

#include <php.h>
#include <zend_fibers.h>

// A gate for each connection (NB_EACH, nonblock_each.c): one fiber of a
// thread at a time is inside a call on a connection, and calls on other
// connections go on meanwhile. nonblock.c asks here for every call of an
// entry at that level, and nonblock_free.c for an object of one that goes.

// The connection a call is made on: that of the object of a method (pdo: a
// statement's is its connection's), else of the first argument when it is
// an object or a resource. An object or a resource is its own connection
// unless it was tied to one (nonblock_roots.c). NULL: the call is on none
// (one that connects).
const void *nb_each_key(const zend_execute_data *ex, bool pdo);

// The connection of an object that goes.
const void *nb_each_object(zend_object *obj);

// NB_EACH_IN: the fiber is inside, and leaves with nb_each_leave().
// NB_EACH_PAST: the fiber inside is calling PHP back, or the request is
// shutting down; the call is made past the gate, where its waits block the
// thread. NB_EACH_ENDED: the context ended at the gate, an exception is
// thrown, and the call is not made.
enum { NB_EACH_ENDED, NB_EACH_IN, NB_EACH_PAST };
int nb_each_enter(const void *conn);
void nb_each_leave(const void *conn);

// Whether the running fiber is inside a call on conn. True for NULL: the
// waits of a call on no connection are nobody else's.
bool nb_each_inside(const void *conn);

// Whether a fiber of the thread is inside a call on any connection.
bool nb_each_in_use(void);

void nb_each_shutdown(void);      // the request shuts down

// From nonblock.c. nb_gate_wait() parks the fiber at a gate until
// nb_gate_next() wakes it, and is false with an exception thrown when its
// context ended first; the entries' own gates are their numbers, so any
// other number is free. nb_calls_back(): whether a fiber that came in at
// frame is in PHP code that its extension called from there.
// nb_pdo_connection(): the connection of a PDO object or of its statement,
// NULL for any other object.
bool nb_gate_wait(zend_long gate);
void nb_gate_next(zend_long gate);
bool nb_calls_back(const zend_fiber *fiber, const zend_execute_data *frame);
zend_fiber *nb_running_fiber(void);
const void *nb_pdo_connection(zend_object *obj);

#endif
