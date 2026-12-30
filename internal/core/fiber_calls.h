#ifndef CAIRO_FIBER_CALLS_H
#define CAIRO_FIBER_CALLS_H

#include <php.h>
#include <ext/standard/basic_functions.h>

// What PHP keeps in the thread's globals while one of its own functions calls
// the app's code: the values that serialize() and unserialize() have met so
// far, which they know for the length of a __serialize(), __sleep(),
// __unserialize() or __wakeup(), and the comparison that usort() and its kin
// were given. PHP counts on such a call to return before anything else of the
// kind begins and ends. Where the app's code waits in it (a __wakeup() that
// connects), another fiber's serialize() counted down what this one had
// counted up, and the next one on the thread went on with memory that was
// freed: the server crashed. And two sorts whose comparisons wait were given
// each other's values.
//
// So a fiber that leaves in the middle of such a call takes it along, and the
// fiber that goes on has none, or its own.
typedef struct {
	bool any;
	unsigned lock;
	struct php_serialize_data *written;
	unsigned written_level;
	struct php_unserialize_data *read;
	unsigned read_level;
	zend_fcall_info compare;   // borrowed, as PHP has it: the call that sorts holds what it names
	zend_fcall_info_cache compare_cache;
} cairo_fiber_calls;

static zend_always_inline php_basic_globals *cairo_basic_globals(void)
{
	return TSRMG_BULK_STATIC(basic_globals_id, php_basic_globals *);
}

// At a switch away from a fiber: the call that it is in goes to c, which is
// NULL where there is no memory for what Cairo keeps of the fiber.
static zend_always_inline void cairo_fiber_calls_leave(cairo_fiber_calls *c)
{
	php_basic_globals *g = cairo_basic_globals();
	if (EXPECTED((g->serialize_lock | g->serialize.level | g->unserialize.level | g->user_compare_fci.size) == 0) || c == NULL) {
		return;
	}
	*c = (cairo_fiber_calls){
		.any = true,
		.lock = g->serialize_lock,
		.written = g->serialize.data,
		.written_level = g->serialize.level,
		.read = g->unserialize.data,
		.read_level = g->unserialize.level,
		.compare = g->user_compare_fci,
		.compare_cache = g->user_compare_fci_cache,
	};
	g->serialize_lock = 0;
	g->serialize.data = NULL;
	g->serialize.level = 0;
	g->unserialize.data = NULL;
	g->unserialize.level = 0;
	g->user_compare_fci.size = 0;
	g->user_compare_fci_cache = empty_fcall_info_cache;
}

// And at the switch back to it.
static zend_always_inline void cairo_fiber_calls_return(cairo_fiber_calls *c)
{
	if (EXPECTED(!c->any)) {
		return;
	}
	php_basic_globals *g = cairo_basic_globals();
	c->any = false;
	g->serialize_lock = c->lock;
	g->serialize.data = c->written;
	g->serialize.level = c->written_level;
	g->unserialize.data = c->read;
	g->unserialize.level = c->read_level;
	g->user_compare_fci = c->compare;
	g->user_compare_fci_cache = c->compare_cache;
}

#endif
