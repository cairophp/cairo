// Output buffers of a fiber's own. See fiber_output.h.

#include <php.h>
#include <main/php_output.h>
#include <zend_extensions.h>
#include <zend_fibers.h>
#include <zend_observer.h>

#include "fiber_output.h"
#include "fibers.h"

// The buffers of a fiber that does not run: PHP's stack of output handlers
// as the fiber left it. The memory of the thread's PHP request, as the
// handlers are.
typedef struct buffers {
	zend_stack handlers;
	php_output_handler *active;
	php_output_handler *running;
	struct buffers *next;  // among the orphans
} buffers;

// Where a fiber's buffers wait while it does not run, among the reserved
// pointers of its context: NULL when it left none open.
static int slot = -1;
static __thread bool apart;                 // cairo_fiber_buffers() was called
static __thread zend_fiber_context *owner;  // whose buffers PHP has now: the scheduler's fiber that ran last, or PHP's main context
static __thread buffers *orphans;           // of fibers that ended with buffers open

// A switch to the fiber whose buffers PHP has costs two comparisons here,
// and one to a fiber with none open three.
static void output_switch(zend_fiber_context *from, zend_fiber_context *to)
{
	(void)from;
	// A fiber that the app made itself (new Fiber) writes into the buffers
	// of the code that resumed it, as a function it called would.
	if (!apart || to == owner || (to != EG(main_fiber_context) && !cairo_fiber_bound(to))) {
		return;
	}
	if (OG(active) != NULL) {
		buffers *b = emalloc(sizeof(*b));
		*b = (buffers){OG(handlers), OG(active), OG(running), NULL};
		zend_stack_init(&OG(handlers), sizeof(php_output_handler *));
		OG(active) = OG(running) = NULL;
		if (owner->status == ZEND_FIBER_STATUS_DEAD) {
			b->next = orphans;
			orphans = b;
		} else {
			owner->reserved[slot] = b;
		}
	}
	owner = to;
	buffers *b = to->reserved[slot];
	if (b != NULL) {
		to->reserved[slot] = NULL;
		zend_stack_destroy(&OG(handlers));  // empty: the fiber that left had none open
		OG(handlers) = b->handlers;
		OG(active) = b->active;
		OG(running) = b->running;
		efree(b);
	}
}

PHP_FUNCTION(cairo_fiber_buffers)
{
	ZEND_PARSE_PARAMETERS_NONE();
	if (slot >= 0) {
		apart = true;
		owner = EG(current_fiber_context);
	}
}

// Frees the handlers of a stack that nobody will close, without calling
// them: a handler is PHP code, which could throw or wait where no code of
// its request runs any more.
static void drop(zend_stack *handlers)
{
	php_output_handler **top;
	while ((top = zend_stack_top(handlers)) != NULL) {
		php_output_handler *handler = *top;
		zend_stack_del_top(handlers);
		php_output_handler_free(&handler);
	}
}

void cairo_fiber_output_idle(void)
{
	if (apart && OG(active) != NULL) {
		drop(&OG(handlers));
		OG(active) = OG(running) = NULL;
	}
}

void cairo_fiber_output_release(void)
{
	while (orphans != NULL) {
		buffers *b = orphans;
		orphans = b->next;
		drop(&b->handlers);
		zend_stack_destroy(&b->handlers);
		efree(b);
	}
}

void cairo_fiber_output_startup(void)
{
	slot = zend_get_resource_handle("cairo output");
	if (slot >= 0) {
		zend_observer_fiber_switch_register(output_switch);
	}
}

void cairo_fiber_output_request_end(void)
{
	apart = false;
	owner = NULL;
	orphans = NULL;
}
