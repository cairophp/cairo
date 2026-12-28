// Whether a request that sleeps whole can still be woken. See deadlock.h.
//
// A channel wakes whoever waits on it when somebody sends, and only code that
// has the channel can send. So a request whose fibers all wait for one another
// is stuck when no other code can get at the channels and locks they wait on.
// PHP counts the references to each value, and its cycle collector knows
// which value leads to which (get_gc). The look here is the collector's:
// from the fibers that sleep, whose frames PHP tells of as it does for a
// suspended fiber, it follows every reference and counts how many it finds to
// each value. A value that has more of them than were found is had by
// something else as well: a static, another request's fiber, C code. Whatever
// it leads to can be reached from there. When none of the things that the
// fibers wait on can, nothing will ever wake them.
//
// Every doubt is on the side of saying nothing: a reference that PHP does not
// tell of, an object that is known by a weak reference, more values than the
// look has room for. Nothing here runs PHP code or changes a value, and its
// memory is libc's: a look must not end a request at its memory limit.

#include <stdint.h>

#include <php.h>
#include <zend_fibers.h>
#include <zend_generators.h>
#include <zend_interfaces.h>

#include "deadlock.h"
#include "extension.h"
#include "fiber_data.h"
#include "fiber_local.h"
#include "under.h"
#include "own.h"

// A value that the fibers lead to, with the references to it found so far.
typedef struct {
	zend_refcounted *value;
	uint32_t found;
	bool sleeper;   // a fiber of the request that sleeps: what it has is had by nobody
	bool waited;    // a fiber can be woken through it
	bool given;     // C code gives it back for a task of another request (cairo_deadlock_given_back())
	bool outside;   // code that does not sleep has it, or has something that leads to it
} node;

#define NODES_MAX 200000
#define ROOM (4 * 1024 * 1024)

struct cairo_look {
	zend_long request;
	LIBC_LIST(node) nodes;         // in the order they were found
	LIBC_MEM(uint32_t) places;     // a hash table: the number of a node plus one, 0 where there is none
	LIBC_LIST(uint32_t) spreading; // nodes that are outside, whose values are to follow
	uint32_t sleepers;             // fibers of the request that were found
	bool spreads;                  // the second pass: from what is outside
	bool failed;                   // no memory, or too many values: nothing is known
	bool reached;                  // something that a fiber waits on is outside
};

static size_t place_of(const cairo_look *look, const zend_refcounted *value)
{
	size_t mask = libc_mem_count(look->places) - 1;
	uint64_t h = (uint64_t)(uintptr_t)value * 0x9E3779B97F4A7C15u;
	size_t at = (size_t)(h >> 32) & mask;
	for (uint32_t n; (n = libc_mem_at(look->places, at)) != 0 && libc_list_at(&look->nodes, n - 1).value != value;) {
		at = (at + 1) & mask;
	}
	return at;
}

static bool more_places(cairo_look *look)
{
	size_t size = libc_mem_count(look->places);
	if (!libc_mem_new(look->places, size == 0 ? 1024 : 2 * size)) {
		return false;
	}
	for (uint32_t i = 0; i < libc_list_count(&look->nodes); i++) {
		libc_mem_at(look->places, place_of(look, libc_list_at(&look->nodes, i).value)) = i + 1;
	}
	return true;
}

// The fiber that object is, when it is one that has begun and is suspended.
static zend_fiber *suspended(zend_refcounted *value)
{
	if (GC_TYPE(value) != IS_OBJECT || ((zend_object *)value)->ce != zend_ce_fiber) {
		return NULL;
	}
	zend_fiber *fiber = (zend_fiber *)value;
	return fiber->context.status == ZEND_FIBER_STATUS_SUSPENDED && fiber->caller == NULL ? fiber : NULL;
}

// The node of value, made when it is new: its number, or UINT32_MAX with the
// look given up.
static uint32_t node_of(cairo_look *look, zend_refcounted *value)
{
	if (libc_mem_count(look->places) / 2 <= libc_list_count(&look->nodes)
		&& (libc_list_count(&look->nodes) >= NODES_MAX || !more_places(look))) {
		look->failed = true;
		return UINT32_MAX;
	}
	size_t at = place_of(look, value);
	uint32_t number = libc_mem_at(look->places, at);
	if (number != 0) {
		return number - 1;
	}
	const zend_fiber *fiber = suspended(value);
	const cairo_fiber_data *d = fiber != NULL ? cairo_fiber_data_of(&fiber->context) : NULL;
	node n = {.value = value, .sleeper = d != NULL && d->request == look->request};
	look->sleepers += n.sleeper;
	if (!libc_list_push(&look->nodes, n)) {
		look->failed = true;
		return UINT32_MAX;
	}
	number = libc_list_count(&look->nodes);
	libc_mem_at(look->places, at) = number;
	return number - 1;
}

static void goes_outside(cairo_look *look, uint32_t number)
{
	node *n = &libc_list_at(&look->nodes, number);
	if (n->outside || n->sleeper) {
		return;
	}
	n->outside = true;
	look->reached = look->reached || n->waited;
	if (!libc_list_push(&look->spreading, number)) {
		look->failed = true;
	}
}

// Whether value is one whose references are followed and counted.
static bool counted(const zval *value)
{
	return Z_REFCOUNTED_P(value) && (Z_TYPE_P(value) == IS_OBJECT || Z_TYPE_P(value) == IS_ARRAY || Z_TYPE_P(value) == IS_REFERENCE)
		&& !(GC_FLAGS(Z_COUNTED_P(value)) & GC_IMMUTABLE);
}

// A reference to value was found.
static void leads_to(cairo_look *look, zend_refcounted *value)
{
	if (look->failed || (GC_FLAGS(value) & GC_IMMUTABLE)) {
		return;
	}
	uint32_t number = node_of(look, value);
	if (number == UINT32_MAX) {
		return;
	}
	if (look->spreads) {
		goes_outside(look, number);
	} else {
		libc_list_at(&look->nodes, number).found++;
	}
}

static void leads_to_zval(cairo_look *look, const zval *value)
{
	if (Z_TYPE_P(value) == IS_INDIRECT) {
		value = Z_INDIRECT_P(value);
	}
	if (counted(value)) {
		leads_to(look, Z_COUNTED_P(value));
	}
}

void cairo_deadlock_holds(cairo_look *look, const zval *value)
{
	leads_to_zval(look, value);
}

void cairo_deadlock_holds_object(cairo_look *look, zend_object *object)
{
	leads_to(look, (zend_refcounted *)object);
}

void cairo_deadlock_on(cairo_look *look, zend_object *thing)
{
	// Named and not found: a reference to it is counted where it is.
	uint32_t number = look->failed ? UINT32_MAX : node_of(look, (zend_refcounted *)thing);
	if (number != UINT32_MAX) {
		libc_list_at(&look->nodes, number).waited = true;
	}
}

void cairo_deadlock_on_object(cairo_look *look, void *object)
{
	cairo_deadlock_on(look, object);
}

void cairo_deadlock_given_back(cairo_look *look, zend_object *thing, zend_object *holder)
{
	if (look->failed || cairo_under_request(holder) == look->request) {
		return;  // it sleeps too
	}
	uint32_t number = node_of(look, (zend_refcounted *)thing);
	if (number != UINT32_MAX) {
		libc_list_at(&look->nodes, number).given = true;
	}
}

// The table of variables that PHP tells of for a frame of a suspended
// fiber (zend_fiber_object_gc()), or NULL: the frame has none, or PHP
// passes it.
static HashTable *variables_of(const zend_execute_data *ex)
{
	if (ex->func == NULL || !ZEND_USER_CODE(ex->func->type) || !(ZEND_CALL_INFO(ex) & ZEND_CALL_HAS_SYMBOL_TABLE)) {
		return NULL;
	}
	if ((ZEND_CALL_INFO(ex) & ZEND_CALL_GENERATOR)
		&& !(((const zend_generator *)ex->return_value)->flags & ZEND_GENERATOR_CURRENTLY_RUNNING)) {
		return NULL;
	}
	return ex->symbol_table;
}

// A file that a function includes has the variables of that function, in one
// table that both frames name, and so has eval(). PHP tells of the values in
// it once for each of the frames, where each value has one reference from
// there: what was found too often is taken back. Counted twice, a reference
// of somebody else's to the same value would look like one of the fiber's.
static void take_back_shared(cairo_look *look, const zend_fiber *fiber)
{
	const HashTable *above = NULL;
	for (const zend_execute_data *ex = fiber->execute_data; ex != NULL && !look->spreads; ex = ex->prev_execute_data) {
		HashTable *table = variables_of(ex);
		if (table != NULL && table == above) {
			zend_ulong number;
			zend_string *name;
			zval *item;
			EACH_KEY_VAL_IND(table, number, name, item) {
				if (counted(item)) {
					uint32_t n = look->failed ? UINT32_MAX : node_of(look, Z_COUNTED_P(item));
					if (n != UINT32_MAX) {
						libc_list_at(&look->nodes, n).found--;
					}
				}
			}
		}
		above = table != NULL ? table : above;
	}
}

// What a suspended fiber has beside what PHP tells of it: the arguments of
// the internal functions on its stack, and the context that Cairo bound it
// to.
static void fiber_leads_to(cairo_look *look, const zend_fiber *fiber)
{
	for (const zend_execute_data *ex = fiber->execute_data; ex != NULL; ex = ex->prev_execute_data) {
		if (ex->func != NULL && !ZEND_USER_CODE(ex->func->type)) {
			for (uint32_t i = 1; i <= ZEND_CALL_NUM_ARGS(ex); i++) {
				leads_to_zval(look, call_arg(ex, i));
			}
		}
	}
	take_back_shared(look, fiber);
	const cairo_fiber_data *d = cairo_fiber_data_of(&fiber->context);
	if (d != NULL && d->context != NULL) {
		leads_to(look, (zend_refcounted *)d->context);
	}
}

static void array_leads_to(cairo_look *look, HashTable *array)
{
	zend_ulong number;
	zend_string *name;
	zval *item;
	EACH_KEY_VAL_IND(array, number, name, item) {
		leads_to_zval(look, item);
	}
}

// The scheduler is on the stack of every request, and it has the own context
// of each that is not over, to end it. It gives that context to nobody, so
// this is no way to what the context leads to (the values of
// Context::set(), the context that run() made current): the scheduler is not
// followed, and the one reference that it has to the context of this request
// is counted as found (nothing_wakes()).
static bool is_scheduler(const zend_refcounted *value)
{
	return GC_TYPE(value) == IS_OBJECT
		&& zend_string_equals_literal(((const zend_object *)value)->ce->name, "Cairo\\Internal\\Scheduler");
}

// Follows every reference that node `number` has.
static void follow(cairo_look *look, uint32_t number)
{
	zend_refcounted *value = libc_list_at(&look->nodes, number).value;
	if (is_scheduler(value)) {
		return;
	}
	if (GC_TYPE(value) == IS_REFERENCE) {
		leads_to_zval(look, &((zend_reference *)value)->val);
	} else if (GC_TYPE(value) == IS_ARRAY) {
		array_leads_to(look, (HashTable *)value);
	} else if (GC_TYPE(value) == IS_OBJECT && !(OBJ_FLAGS((zend_object *)value) & IS_OBJ_FREE_CALLED)) {
		zend_object *object = (zend_object *)value;
		zval *table = NULL;
		int n = 0;
		HashTable *properties = object->handlers->get_gc(object, &table, &n);
		for (int i = 0; i < n; i++) {
			leads_to_zval(look, &table[i]);
		}
		if (properties != NULL) {
			leads_to(look, (zend_refcounted *)properties);
		}
		const zend_fiber *fiber = suspended(value);
		if (fiber != NULL) {
			fiber_leads_to(look, fiber);
		}
	}
}

// Whether something that is not found here has the value of n, or can get at
// it: a reference that was not found, a weak one, or C code that will give it
// back.
static bool had_elsewhere(const node *n)
{
	return n->given || n->found != GC_REFCOUNT(n->value)
		|| (GC_TYPE(n->value) == IS_OBJECT && (OBJ_FLAGS((zend_object *)n->value) & (IS_OBJ_WEAKLY_REFERENCED | IS_OBJ_FREE_CALLED)));
}

// The contexts between a wait and its request's own can be ended by
// themselves, by whoever has them (cancel()), which ends the wait. Not one in
// await(), which the end of its task alone ends.
static void contexts_on(cairo_look *look, zend_object *context)
{
	for (zend_object *up; (up = cairo_under_above(context)) != NULL && !cairo_under_detached(context); context = up) {
		cairo_deadlock_on(look, context);
	}
}

static zend_object *own_context(zend_object *context)
{
	for (zend_object *up; (up = cairo_under_above(context)) != NULL;) {
		context = up;
	}
	return context;
}

static bool nothing_wakes(cairo_look *look, const cairo_asleep *fibers, size_t count)
{
	const cairo_request_fibers all = cairo_local_fibers(look->request);
	if (!all.over) {
		cairo_deadlock_holds_object(look, own_context(fibers[0].context));  // the scheduler's
	}
	for (size_t i = 0; i < count; i++) {
		if (node_of(look, (zend_refcounted *)&fibers[i].fiber->std) == UINT32_MAX) {
			return false;
		}
		fibers[i].waited->on(look, fibers[i].waited->wait);
		if (fibers[i].task == NULL) {
			contexts_on(look, fibers[i].context);
		}
	}
	for (uint32_t i = 0; i < libc_list_count(&look->nodes) && !look->failed; i++) {
		follow(look, i);
	}
	if (look->sleepers != all.bound) {
		return false;  // one that is not among those that were given: nothing is known of its wait
	}
	look->spreads = true;
	for (uint32_t i = 0; i < libc_list_count(&look->nodes) && !look->failed && !look->reached; i++) {
		if (had_elsewhere(&libc_list_at(&look->nodes, i))) {
			goes_outside(look, i);
		}
	}
	for (uint32_t i = 0; i < libc_list_count(&look->spreading) && !look->failed && !look->reached; i++) {
		follow(look, libc_list_at(&look->spreading, i));
	}
	return !look->failed && !look->reached;
}

int64_t cairo_deadlock_limit(zend_object *context)
{
	for (zend_object *up; !cairo_under_detached(context) && (up = cairo_under_above(context)) != NULL;) {
		context = up;
	}
	return cairo_under_deadline(context);
}

// Has the runtime log where every fiber of the request waits and end those
// waits (Cairo\Internal\deadlock()): the ones in await() end with the tasks
// they wait for, whose own waits throw, and by themselves where all of them
// are in await().
static void end_waits(const cairo_asleep *fibers, size_t count)
{
	// A function that every thread has from its start, and not the class: a
	// class that is not loaded yet is asked of the app's class loaders, and
	// one that throws or exits here, outside every request, would end the
	// thread.
	zend_function *end = zend_hash_str_find_ptr(EG(function_table), ZEND_STRL("cairo\\internal\\deadlock"));
	if (end == NULL) {
		return;
	}
	size_t joins = 0;
	for (size_t i = 0; i < count; i++) {
		joins += fibers[i].task != NULL;
	}
	OWN_ARGS(args, 3);
	OWN_VAL(none);
	zval *asleep = arg(args, 0), *contexts = arg(args, 1), *tasks = arg(args, 2);
	array_init_size(asleep, (uint32_t)count);
	array_init_size(contexts, (uint32_t)count);
	array_init(tasks);
	for (size_t i = 0; i < count; i++) {
		OWN_VAL(fiber);
		ZVAL_OBJ_COPY(val_of(&fiber), &fibers[i].fiber->std);
		arr_push(asleep, &fiber);
		if (fibers[i].task == NULL || joins == count) {
			OWN_VAL(context);
			ZVAL_OBJ_COPY(val_of(&context), fibers[i].context);
			arr_push(contexts, &context);
		}
		if (joins == count) {
			OWN_VAL(task);
			ZVAL_OBJ_COPY(val_of(&task), fibers[i].task);
			arr_push(tasks, &task);
		}
	}
	own_call_known(end, NULL, args, &none);
}

bool cairo_deadlock(zend_long request, const cairo_asleep *fibers, size_t count)
{
	// PHP lists what an object leads to in a buffer of the request's memory,
	// which may have to grow: not where that could be its fatal error.
	if (PG(memory_limit) > 0 && zend_memory_usage(true) + ROOM > (size_t)PG(memory_limit)) {
		return false;
	}
	cairo_look look = {.request = request};
	bool stuck = nothing_wakes(&look, fibers, count);
	if (stuck) {
		end_waits(fibers, count);
	}
	libc_list_drop(&look.nodes);
	libc_list_drop(&look.spreading);
	libc_mem_drop(look.places);
	return stuck;
}
