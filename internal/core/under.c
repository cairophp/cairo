// The context that a wait which begins in C is under. See under.h.

#include <stdint.h>
#include <time.h>

#include <php.h>
#include <zend_exceptions.h>
#include <zend_fibers.h>
#include <zend_interfaces.h>

#include "extension.h"
#include "fibers.h"
#include "parked.h"
#include "under.h"
#include "own.h"

#define SLEEP 0  // Waits::SLEEP: what the fiber waits in, for its request's probe

// Where a Cairo\Context keeps what a wait asks it for: the places of its
// properties, which are the same in every thread and every request, looked
// up once for the thread. The methods that decide (endedAs(),
// Waits::exceptionOf()) are PHP's and are called when a context has ended;
// a fiber that waits under a live context reads four properties.
static __thread struct {
	uint32_t request, ended, parent, detached, tick;
	bool known, missing;
} at;

static bool place_of(zend_class_entry *ce, const char *name, size_t len, uint32_t *offset)
{
	zend_property_info *info = zend_hash_str_find_ptr(&ce->properties_info, name, len);
	if (info == NULL || (info->flags & ZEND_ACC_STATIC)) {
		return false;
	}
	*offset = info->offset;
	return true;
}

// Whether context is a Cairo\Context whose properties are where C reads
// them. The class is asked by its name at every wait: an object of another
// class must never be read at these places.
static bool readable(zend_object *context)
{
	zend_class_entry *ce = context->ce;
	if (!zend_string_equals_literal(ce->name, "Cairo\\Context")) {
		return false;
	}
	if (!at.known && !at.missing) {
		at.known = place_of(ce, ZEND_STRL("requestId"), &at.request) && place_of(ce, ZEND_STRL("ended"), &at.ended)
			&& place_of(ce, ZEND_STRL("parent"), &at.parent) && place_of(ce, ZEND_STRL("detached"), &at.detached)
			&& place_of(ce, ZEND_STRL("tick"), &at.tick);
		at.missing = !at.known;
	}
	return at.known;
}

int64_t cairo_under_now(void)
{
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);  // the clock of hrtime(), which a context's tick is on
	return (int64_t)ts.tv_sec * 1000000000 + ts.tv_nsec;
}

int64_t cairo_under_deadline(zend_object *context)
{
	if (!readable(context)) {
		return INT64_MAX;
	}
	const zval *tick = OBJ_PROP(context, at.tick);
	return Z_TYPE_P(tick) == IS_LONG ? Z_LVAL_P(tick) : INT64_MAX;
}

zend_object *cairo_under_above(zend_object *context)
{
	if (!readable(context)) {
		return NULL;
	}
	const zval *parent = OBJ_PROP(context, at.parent);
	return Z_TYPE_P(parent) == IS_OBJECT ? Z_OBJ_P(parent) : NULL;
}

zend_long cairo_under_request(zend_object *context)
{
	const zval *request = readable(context) ? OBJ_PROP(context, at.request) : NULL;
	return request != NULL && Z_TYPE_P(request) == IS_LONG ? Z_LVAL_P(request) : 0;
}

bool cairo_under_detached(zend_object *context)
{
	return readable(context) && Z_TYPE_P(OBJ_PROP(context, at.detached)) == IS_TRUE;
}

bool cairo_under_throw_ended(zend_object *context)
{
	OWN_VAL(how);
	zend_call_method_with_0_params(context, context->ce, NULL, "endedas", val_of(&how));
	if (Z_TYPE_P(val_of(&how)) != IS_STRING) {
		return EG(exception) != NULL;
	}
	OWN_STR(name);
	str_set(&name, "Cairo\\Internal\\Waits", sizeof("Cairo\\Internal\\Waits") - 1);
	zend_class_entry *waits = zend_lookup_class(str_of(&name));
	OWN_VAL(error);
	OWN_VAL(self);
	ZVAL_OBJ_COPY(val_of(&self), context);
	if (waits != NULL) {
		zend_call_method_with_2_params(NULL, waits, NULL, "exceptionof", val_of(&error), val_of(&self), val_of(&how));
	}
	if (Z_TYPE_P(val_of(&error)) == IS_OBJECT && EG(exception) == NULL) {
		zval thrown;  // PHP takes the exception with its count
		ZVAL_UNDEF(&thrown);
		val_move(&thrown, val_of(&error));
		zend_throw_exception_object(&thrown);
	} else if (EG(exception) == NULL) {
		zend_throw_error(NULL, "the context has ended");
	}
	return true;
}

// Whether a readable context was ended, it or one it derives from.
static bool was_ended(zend_object *context)
{
	for (zend_object *up = context; up != NULL;) {
		if (Z_TYPE_P(OBJ_PROP(up, at.ended)) == IS_STRING) {
			return true;
		}
		zval *parent = OBJ_PROP(up, at.parent);
		up = Z_TYPE_P(OBJ_PROP(up, at.detached)) != IS_TRUE && Z_TYPE_P(parent) == IS_OBJECT ? Z_OBJ_P(parent) : NULL;
	}
	return false;
}

// Whether a readable context has ended by now: it or one it derives from
// was ended, or its own deadline, the earliest of those above it, is past.
static bool ended_by_now(zend_object *context, int64_t until)
{
	return was_ended(context) || (until != INT64_MAX && cairo_under_now() >= until);
}

// Whether the deadline of a wait that is about to begin was past when the
// fiber that runs got the thread, which the thread has a reading of the
// clock from (loop.c): a reading of its own was 25 ns for each wait of a
// request with a deadline. What the
// fiber computed since is not counted: a wait whose deadline passed
// meanwhile begins, with a timer that is due, and the loop's next turn ends
// it with the context's exception, as it ends a wait whose deadline passes
// a moment after it began. After a wait the clock itself is read
// (ended_by_now()).
static bool past_when_resumed(int64_t until)
{
	if (until == INT64_MAX) {
		return false;
	}
	int64_t since = cairo_thread_runs_since(cairo_thread_id());
	return (since != 0 ? since : cairo_under_now()) >= until;
}

int cairo_under_of(zend_object *context, cairo_under *u)
{
	if (context == NULL || !readable(context) || Z_TYPE_P(OBJ_PROP(context, at.request)) != IS_LONG) {
		return CAIRO_UNDER_ELSEWHERE;
	}
	u->context = context;
	u->request = Z_LVAL_P(OBJ_PROP(context, at.request));
	if (u->request == 0) {
		return CAIRO_UNDER_ELSEWHERE;
	}
	// Its deadline, which a context has as a tick from when it is made.
	zval *tick = OBJ_PROP(context, at.tick);
	u->until = Z_TYPE_P(tick) == IS_LONG ? Z_LVAL_P(tick) : INT64_MAX;
	return (was_ended(context) || past_when_resumed(u->until)) && cairo_under_throw_ended(context)
		? CAIRO_UNDER_ENDED : CAIRO_UNDER_PARK;
}

bool cairo_under_has_ended(const cairo_under *u)
{
	return ended_by_now(u->context, u->until);
}

bool cairo_under_ended(const cairo_under *u)
{
	return ended_by_now(u->context, u->until) && cairo_under_throw_ended(u->context);
}

zend_long cairo_under_wait_id(void)
{
	static __thread zend_long last;  // for the thread's life: an id is never used again
	if (last == 0) {
		last = (zend_long)1 << 62;
	}
	return ++last;
}

// cairo_sleep(float $seconds): bool
// Cairo\sleep() and the hooked sleeps of a fiber of a request
// (Waits::sleep()): parks it for $seconds, or until its context ends, whose
// exception is then thrown. A time that is not more than none (negative,
// NAN) is none, and one of thirty years or more is no limit, as for
// Waits::park(). False, with nothing done, where the wait is PHP's to
// decide.
PHP_FUNCTION(cairo_sleep)
{
	double seconds;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_DOUBLE(seconds)
	ZEND_PARSE_PARAMETERS_END();
	cairo_under u;
	int where = cairo_under_of(EG(active_fiber) != NULL ? cairo_fiber_current() : NULL, &u);
	if (where == CAIRO_UNDER_ELSEWHERE) {
		RETURN_FALSE;
	}
	if (where == CAIRO_UNDER_ENDED) {
		RETURN_THROWS();
	}
	int64_t until = u.until;
	double time = seconds > 0 ? seconds : 0.0;  // NAN is no time, by a comparison that it fails
	if (time < 1e9) {
		int64_t limit = cairo_under_now() + (int64_t)(time * 1e9);
		if (limit < until) {
			until = limit;
		}
	}
	cairo_park_fiber(cairo_under_wait_id(), u.context, u.request, until, SLEEP, NULL);
	if (EG(exception) != NULL || cairo_under_ended(&u)) {
		RETURN_THROWS();
	}
	RETURN_TRUE;
}
