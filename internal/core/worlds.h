#ifndef CAIRO_WORLDS_H
#define CAIRO_WORLDS_H

#include <php.h>
#include <zend_fibers.h>

// Worlds (Cairo\World): each has its own values for the static properties
// of the app's classes, which are in the properties while a fiber that runs
// in it runs. A booted app of a framework keeps its state in statics, so
// several apps on one thread need a world each.

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_world_new, 0, 0, 1)
	ZEND_ARG_INFO(0, runtime)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_world, 0, 0, 1)
	ZEND_ARG_INFO(0, world)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_world_keep, 0, 0, 2)
	ZEND_ARG_INFO(0, runtime)
	ZEND_ARG_INFO(0, objects)
ZEND_END_ARG_INFO()

PHP_FUNCTION(cairo_world_new);
PHP_FUNCTION(cairo_world_keep);
PHP_FUNCTION(cairo_world_free);
PHP_FUNCTION(cairo_world_enter);

// The fiber of ctx was bound to a context: it runs in the world of the code
// that bound it (inherit: an async() task runs in its parent's), or in none.
// Called from PHP functions only (fibers.c).
void cairo_world_bind_fiber(zend_fiber_context *ctx, bool inherit);

// Whether the thread has worlds: a Cairo\World was made on it.
bool cairo_worlds_on(void);

// Whether slot, a static property, has a value per world.
bool cairo_world_has(const zval *slot);

// Registers the observers, at module startup.
void cairo_worlds_startup(void);

// At request shutdown, once no fiber is left: frees the worlds and the
// thread's tables of them, which are the request's memory.
void cairo_worlds_shutdown(void);

// After request shutdown: the worlds were the request's memory.
void cairo_worlds_request_end(void);

#endif
