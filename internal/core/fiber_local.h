#ifndef CAIRO_FIBER_LOCAL_H
#define CAIRO_FIBER_LOCAL_H

#include <php.h>
#include <zend_fibers.h>

#include "fiber_data.h"

// Request-local statics (Cairo\RequestLocal): static properties that hold
// one request's state. Each request on a thread keeps its own value, swapped
// into the property when one of its fibers runs. A registered ini setting
// (cairo_local_ini()) is a request's own the same way.

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_local_register, 0, 0, 2)
	ZEND_ARG_INFO(0, class)
	ZEND_ARG_INFO(0, property)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_cairo_local_end, 0, 1, IS_STRING, 1)
	ZEND_ARG_INFO(0, request)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_cairo_local_ini, 0, 1, _IS_BOOL, 0)
	ZEND_ARG_TYPE_INFO(0, name, IS_STRING, 0)
ZEND_END_ARG_INFO()

PHP_FUNCTION(cairo_local_register);
PHP_FUNCTION(cairo_local_ini);
// The setting is each request's own from now on (cairo_local_ini()). False
// when there is no room for one more, or a request has started.
bool cairo_local_ini_own(zend_ini_entry *e);
// Whether it is: it moves by itself at a switch.
bool cairo_local_ini_is(const zend_ini_entry *e);

// Those settings hold no literal of the code that set them from here on: for
// code that is about to go, its literals with it.
void cairo_local_ini_settle(void);

// Whether a setting gets the value of the request that runs next, right now:
// for a setting's own handler, which no code of the app asked then.
bool cairo_local_ini_moves(void);

PHP_FUNCTION(cairo_local_end);

// The fiber of ctx runs for request from now on (0: for none), with that
// request's values in the statics; ctx may be PHP's main context, for code
// that runs on the thread's own stack (a classic request). Called from PHP
// functions only (fibers.c), before the fiber runs for the request.
void cairo_local_bind_fiber(zend_fiber_context *ctx, zend_long request);

// request is this thread's program (mainthread.c): its fibers have the
// thread's own values, which the requests on the thread start from, and not
// a copy of them.
void cairo_local_program(zend_long request);

// Whether slot, a static property, is registered.
bool cairo_local_has(const zval *slot);

// A value that code passed by reference is a reference that the typed
// property is a source of, as long as it is the property's value. It stops
// being so when the store it waits in is freed: whoever else holds it may
// assign it any type from then on.
void cairo_leave_property(zval *value, const zend_property_info *info);

// PHP destroys the fiber that d is of: its store (d->local, NULL: the boot
// store) loses the fiber's reference.
void cairo_local_fiber_destroyed(cairo_fiber_data *d);

// The fibers that are bound to a request.
typedef struct {
	uint32_t bound;
	bool over;  // the request has ended: these are tasks that outlived it
} cairo_request_fibers;
cairo_request_fibers cairo_local_fibers(zend_long request);

// Registers the fiber switch observer, at module startup.
void cairo_fiber_local_startup(void);

// At request shutdown, once an extension has freed the states that the
// requests kept of the thread's (a cairo_request_keeps): forgets the
// requests' entries, which led to them.
void cairo_local_states_freed(void);

// At request shutdown, once no fiber is left: frees the stores and the lists
// of slots.
void cairo_local_shutdown(void);

// After request shutdown: the entries go, and the thread holds no request's
// state. The slots and the stores were the request's memory, which the layer
// forgets by itself (own_request_ended()).
void cairo_local_request_end(void);

#endif
