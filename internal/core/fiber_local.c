// Request-local statics. A registered static property is a slot: while a
// fiber of request R runs, the slot holds R's value, and the values of the
// other requests on the thread wait in their stores. At a fiber switch
// between two requests, each slot's value moves out to the store of the
// request that was running and the next request's value moves in: zval
// moves, no copies and no refcounting. A switch within one request, or
// any switch on a thread with no slot, costs one comparison.
//
// The boot store holds the values outside any request (the scheduler,
// server.php); a request starts with copies of them, and a fiber bound to no
// request runs with the values of whoever resumed it. A request's store is
// referenced by the request, until cairo_local_end(), and by each fiber
// bound to it, so it lives as long as any of its fibers. The fibers of a
// program (`cairo run`) are bound to the boot store itself: what the program
// sets is where the requests that run beside it on its thread start.
//
// A registered ini setting (cairo_local_ini()) is a request's own the same
// way, for what PHP keeps there and PHP-FPM would take back at the end of a
// request (the default locale). PHP has the setting once for the thread, so
// a store remembers what it was when its request last ran, and the value
// is set again when a fiber of another request runs next. A switch to
// PHP's main context, where the scheduler runs no code of the app, sets
// nothing: a request that goes on after its own wait finds its value there
// and pays a comparison.

#include <php.h>
#include <zend_fibers.h>
#include <zend_extensions.h>
#include <zend_ini.h>
#include <zend_observer.h>

#include "extension.h"
#include "fiber_data.h"
#include "fiber_local.h"
#include "script_fatal.h"
#include "switch_guard.h"
#include "worlds.h"

#include "request_memory.h"
#include "own.h"

// The ini settings a thread can have registered: each costs every switch
// between two requests a comparison.
#define CAIRO_LOCAL_INI_MAX 8

typedef struct cairo_local_store {
	uint32_t refs;
	bool ended;         // its request is over: fibers alone hold it, and the last takes it out of cairo_requests
	zend_long request;  // its key there
	LIST(zval) values;  // one per slot; UNDEF while its request runs
	// What each registered ini setting was when the request last ran (NULL:
	// what PHP started the thread with), read when another request ran next.
	zend_string *ini[CAIRO_LOCAL_INI_MAX];
	struct cairo_local_store *next_dead;
} cairo_local_store;

// All per thread, in the memory of its PHP request: each PHP request registers
// its slots when it runs server.php, and the layer forgets them at its end.
// The two lists of slots are as long as one another, and so are the values
// of every store: a store is made once the slots are.
REQUEST_LIST(zval *, cairo_slots);  // the static properties
REQUEST_LIST(zend_property_info *, cairo_slot_infos);  // their declarations, for their types
static __thread HashTable cairo_requests;  // request id -> its store, until the request is over and no fiber has it
REQUEST_FLAG(cairo_requests_init);
REQUEST_STRUCTS(cairo_local_store, cairo_boot, 1);
REQUEST_PTR(cairo_local_store *, cairo_live);  // whose values are in the slots; NULL: the boot store
REQUEST_PTR(zend_long, cairo_program);  // the request that is this thread's program, 0 on any other thread
REQUEST_PTR(cairo_local_store *, cairo_dead);  // unreferenced, freed at the next safe point
REQUEST_PTR(uint32_t, cairo_stores);  // the stores that requests have, until each is freed
REQUEST_STRUCTS(zend_ini_entry *, cairo_inis, CAIRO_LOCAL_INI_MAX);  // the registered ini settings
REQUEST_PTR(uint32_t, cairo_ini_count);
REQUEST_PTR(cairo_local_store *, cairo_ini_live);  // whose settings PHP has now; NULL: nobody's that still runs

// What each request keeps of the thread's state that the extensions name
// (cairo_request_keeps): the running request's is in PHP's globals, and a
// request's that another switched out waits in the request's entry until
// one of its fibers runs again or the request ends. A thread has an entry
// for each request that a fiber of it is bound to, in buckets by the
// request's low bits: a switch looks one up without walking every request
// in flight. An entry counts the fibers bound to its request and goes with
// the last of them once the request has ended, so a task that outlives its
// request keeps none past its own end; what such a task leaves is nobody's.
// Entries are libc's memory: a switch reads them, and the binding of a fiber
// makes them. Each is owned by one place, its bucket or the entry before it
// there. What an entry's states point to is the extension's, which
// frees it as the PHP request shuts down, so the thread forgets the entries
// then (cairo_local_states_freed()) and frees nothing of theirs.
#define CAIRO_REQUEST_STATES_MAX 8
#define CAIRO_REQUEST_BUCKETS 256
static const cairo_request_keeps *cairo_states[CAIRO_REQUEST_STATES_MAX];
static int cairo_state_count;

typedef struct cairo_request_entry cairo_request_entry;
LIBC_SLOT(cairo_request_entry, cairo_entry_slot);
struct cairo_request_entry {
	zend_long request;
	uint32_t fibers;   // bound to the request
	bool ended;
	bool held;         // its states wait for it to run again
	void *states[CAIRO_REQUEST_STATES_MAX];
	cairo_request_memory memory;
	cairo_entry_slot next;
};
static __thread cairo_entry_slot cairo_entries[CAIRO_REQUEST_BUCKETS];
static __thread uint32_t cairo_entry_count;
static __thread uint32_t cairo_held_count;      // entries whose states wait
static __thread zend_long cairo_state_request;   // whose is in PHP's globals; 0: nobody's

static cairo_entry_slot *cairo_bucket(zend_long request)
{
	return &cairo_entries[(zend_ulong)request & (CAIRO_REQUEST_BUCKETS - 1)];
}

static cairo_request_entry *cairo_entry(zend_long request)
{
	for (cairo_request_entry *e = libc_in(*cairo_bucket(request)); e != NULL; e = libc_in(e->next)) {
		if (e->request == request) {
			return e;
		}
	}
	return NULL;
}

// An entry for request, the first of its bucket, or NULL: with no memory for
// one, the request keeps no state over a switch. Out of line, as the other
// things here that a request does once: inside the functions that every task
// and every switch call, each cost them registers to save.
static zend_never_inline cairo_request_entry *cairo_entry_new(zend_long request)
{
	OWN_LIBC_ONE(cairo_request_entry, made);
	if (!libc_one(made)) {
		return NULL;
	}
	cairo_entry_slot *first = cairo_bucket(request);
	libc_at(made).request = request;
	libc_move(libc_at(made).next, *first);
	libc_keep(*first, made);
	cairo_entry_count++;
	return libc_in(*first);
}

// Drops the states that wait in e: all of them, or without those that a
// fiber of its request may be in the middle of (with_fibers).
static void cairo_entry_drop_states(cairo_request_entry *e, bool all)
{
	if (!e->held) {
		return;
	}
	bool stays = false;
	for (int i = 0; i < cairo_state_count && i < CAIRO_REQUEST_STATES_MAX; i++) {
		if (e->states[i] == NULL) {
			continue;
		}
		if (!all && cairo_states[i]->with_fibers) {
			stays = true;
			continue;
		}
		cairo_states[i]->drop(e->states[i]);
		e->states[i] = NULL;
	}
	if (!stays) {
		e->held = false;
		cairo_held_count--;
	}
}

// State i waits in e until a fiber of its request runs.
static void cairo_entry_put(cairo_request_entry *e, int i, void *state)
{
	if (!e->held) {
		e->held = true;
		cairo_held_count++;
	} else if (e->states[i] != NULL) {
		cairo_states[i]->drop(e->states[i]);
	}
	e->states[i] = state;
}

static zend_never_inline void cairo_entry_remove(cairo_request_entry *e)
{
	cairo_entry_drop_states(e, true);
	cairo_request_memory_end(&e->memory);
	cairo_entry_slot *at = cairo_bucket(e->request);
	while (libc_in(*at) != NULL && libc_in(*at) != e) {
		at = &libc_in(*at)->next;
	}
	if (libc_in(*at) == NULL) {
		return;
	}
	OWN_LIBC_ONE(cairo_request_entry, out);
	libc_take(out, *at);
	libc_move(*at, libc_at(out).next);
	cairo_entry_count--;
}

// A fiber is bound to request (0: to none) instead of old.
static void cairo_entry_rebind(zend_long old, zend_long request)
{
	if (old == request) {
		return;
	}
	if (request != 0) {
		cairo_request_entry *e = cairo_entry(request);
		if (e == NULL) {
			e = cairo_entry_new(request);
		}
		if (e != NULL) {
			e->fibers++;
		}
	}
	cairo_request_entry *o = old != 0 ? cairo_entry(old) : NULL;
	if (o != NULL && o->fibers > 0 && --o->fibers == 0 && o->ended) {
		cairo_entry_remove(o);
	}
}

cairo_request_fibers cairo_local_fibers(zend_long request)
{
	const cairo_request_entry *e = cairo_entry(request);
	return e != NULL ? (cairo_request_fibers){e->fibers, e->ended} : (cairo_request_fibers){.over = true};
}

// The states that request left go back in place.
static void cairo_states_give(zend_long request)
{
	cairo_request_entry *in = cairo_held_count > 0 ? cairo_entry(request) : NULL;
	if (in == NULL || !in->held) {
		return;
	}
	for (int i = 0; i < cairo_state_count; i++) {
		if (in->states[i] != NULL) {
			cairo_states[i]->give(in->states[i]);
			in->states[i] = NULL;
		}
	}
	in->held = false;
	cairo_held_count--;
}

// A fiber of request runs: the state of the request that ran before goes to
// its entry, and the one request left comes back. A switch inside one
// request compares two numbers. A state that an extension could not take
// (no memory) it has cleared: the outgoing request loses it, and the
// incoming one does not read it.
static void cairo_state_enter(zend_long request)
{
	cairo_request_entry *out = NULL;
	bool looked = false;
	for (int i = cairo_state_count - 1; i >= 0; i--) {   // the code, which is the first, comes out last
		if (cairo_states[i]->empty()) {
			continue;
		}
		void *state = cairo_states[i]->take();
		if (state == NULL) {
			continue;
		}
		if (!looked) {
			out = cairo_state_request != 0 ? cairo_entry(cairo_state_request) : NULL;
			looked = true;
		}
		if (out == NULL || (out->ended && !cairo_states[i]->with_fibers)) {
			cairo_states[i]->drop(state);  // nobody's: a request that ended, or the thread's own code
			continue;
		}
		cairo_entry_put(out, i, state);
	}
	cairo_states_give(request);
	cairo_state_request = request;
}

bool cairo_request_has_tasks(void)
{
	const cairo_request_entry *e = cairo_state_request != 0 ? cairo_entry(cairo_state_request) : NULL;
	return e != NULL && e->fibers > 1;
}

void cairo_local_states_around(void (*change)(void *arg), void *arg)
{
	zend_long request = cairo_state_request;
	cairo_state_enter(0);
	change(arg);
	cairo_states_give(request);
	cairo_state_request = request;
}

// The request whose state is in PHP's globals is over: the thread is left
// with none. e: its entry, when fibers of it run on.
static void cairo_states_leave(cairo_request_entry *e)
{
	for (int i = cairo_state_count - 1; i >= 0; i--) {
		void *state = cairo_states[i]->empty() ? NULL : cairo_states[i]->take();
		if (state == NULL) {
			continue;
		}
		if (e != NULL && cairo_states[i]->with_fibers) {
			cairo_entry_put(e, i, state);
		} else {
			cairo_states[i]->drop(state);
		}
	}
}

// What drop() kept back, because it can run in a switch, is freed: the last
// one first, because a request's values name its code's strings and classes
// (a key that a script gave $_SERVER), and its code is the first.
static void cairo_states_sweep(void)
{
	for (int i = cairo_state_count - 1; i >= 0; i--) {
		if (cairo_states[i]->sweep != NULL) {
			cairo_states[i]->sweep();
		}
	}
}

// For the tests' binary (test/probe/main_errors.go): how many requests the
// thread has an entry for, and how many of those hold a state.
void cairo_local_request_entries(unsigned int *entries, unsigned int *held)
{
	*entries = cairo_entry_count;
	*held = cairo_held_count;
}

// Cairo's own PHP that runs on PHP's main context between the fibers of the
// requests (the scheduler) runs with the state of the request that ran last,
// which nothing moves: it must leave no last error, or that request would
// find it. The tests' binary defines this (test/probe/main_errors.go), and
// then the main context runs with no request's state, and what it left
// there is told to it and dropped, so a change that leaves one fails a test
// (test/last_errors_test.go). No other binary has it: one load and a branch.
extern void cairo_main_errors_test_seen(bool left) __attribute__((weak));
static __thread void *cairo_main_held[CAIRO_REQUEST_STATES_MAX];
static __thread bool cairo_main_checked;

// Out of line: with its loops inside the switch's function, every switch
// saved six registers for a check that only the tests' binary makes.
static zend_never_inline void cairo_main_errors_check(zend_fiber_context *to)
{
	if (to == EG(main_fiber_context)) {
		if (!cairo_main_checked && cairo_state_request != 0) {
			for (int i = 0; i < cairo_state_count; i++) {
				cairo_main_held[i] = cairo_states[i]->empty() ? NULL : cairo_states[i]->take();
			}
			cairo_main_checked = true;
		}
		return;
	}
	if (!cairo_main_checked) {
		return;
	}
	bool left = false;
	for (int i = 0; i < cairo_state_count; i++) {
		if (!cairo_states[i]->empty()) {
			void *state = cairo_states[i]->take();
			if (state != NULL) {
				cairo_states[i]->drop(state);
			}
			left = true;
		}
		if (cairo_main_held[i] != NULL) {
			cairo_states[i]->give(cairo_main_held[i]);
			cairo_main_held[i] = NULL;
		}
	}
	cairo_main_checked = false;
	cairo_main_errors_test_seen(left);
}

static cairo_local_store *cairo_running(void)
{
	return cairo_live != NULL ? cairo_live : cairo_boot;
}

void cairo_leave_property(zval *value, const zend_property_info *info)
{
	if (!Z_ISREF_P(value) || !ZEND_REF_HAS_TYPE_SOURCES(Z_REF_P(value))) {
		return;
	}
	const zend_property_info *source;
	ZEND_REF_FOREACH_TYPE_SOURCES(Z_REF_P(value), source) {
		if (source == info) {
			ZEND_REF_DEL_TYPE_SOURCE(Z_REF_P(value), info);
			return;
		}
	} ZEND_REF_FOREACH_TYPE_SOURCES_END();
}

// Whether the setting's value is a literal of the code that set it, which
// nobody counts a reference to: with opcache off a script's literals go with
// the script, and its request's settings are read after it.
static bool cairo_ini_literal(const zend_ini_entry *e)
{
	return e->modified && e->value != NULL && (GC_FLAGS(e->value) & (IS_STR_INTERNED | IS_STR_PERMANENT)) == IS_STR_INTERNED;
}

static void cairo_ini_copy(void *entry)
{
	zend_ini_entry *e = entry;
	str_set(&e->value, ZSTR_VAL(e->value), ZSTR_LEN(e->value));
}

// What the setting is now, for a store to keep in place of what it kept: a
// value that was set while the thread ran is a string of this thread's. One
// that was never set is PHP's own, which every thread shares: nobody counts
// a reference to it, and the place is empty for it.
static void cairo_ini_keep(zend_string **place, zend_ini_entry *e)
{
	if (UNEXPECTED(cairo_ini_literal(e))) {
		cairo_switch_guarded(cairo_ini_copy, e);
	}
	if (e->modified && e->value != NULL && !cairo_ini_literal(e)) {
		str_share(place, e->value);
	} else {
		str_drop(place);
	}
}

// Whether the setting has the value already (NULL: the one PHP started with).
static bool cairo_ini_has(const zend_ini_entry *e, const zend_string *want)
{
	if (want == NULL) {
		return !e->modified;
	}
	return e->modified && e->value != NULL && (e->value == want || zend_string_equals(e->value, want));
}

typedef struct {
	zend_ini_entry *entry;
	zend_string *value;  // NULL: the one PHP started with
} cairo_ini_change;

static void cairo_ini_change_to(void *change)
{
	const cairo_ini_change *c = change;
	zend_ini_entry *e = c->entry;
	if (c->value == NULL) {
		zend_restore_ini_entry(e->name, ZEND_INI_STAGE_RUNTIME);
		return;
	}
	// A value that the setting took before: its handler takes it again. Where
	// it does not now (no memory), the setting is PHP's own value rather than
	// what the request that ran before left.
	if (zend_alter_ini_entry_ex(e->name, c->value, ZEND_INI_USER, ZEND_INI_STAGE_RUNTIME, true) != SUCCESS && e->modified) {
		zend_restore_ini_entry(e->name, ZEND_INI_STAGE_RUNTIME);
	}
}

// Gives the setting the value a request left it with. No PHP code runs for
// it: an ini setting's handler is C, so this is safe inside a fiber switch.
// The handler can allocate, so a value that differs is set under the guard
// (switch_guard.h); most switches find the value there and set nothing.
static void cairo_ini_set(zend_ini_entry *e, zend_string *want)
{
	if (cairo_ini_has(e, want)) {
		return;
	}
	cairo_ini_change change = {.entry = e, .value = want};
	cairo_switch_guarded(cairo_ini_change_to, &change);
}

static __thread bool cairo_ini_moves;   // a setting gets the value of the request that runs next

// A fiber of the request of in runs next: PHP gets its ini settings, and
// the request that ran before keeps what PHP had. Out of line, and the last
// thing a move does: a thread with no such setting, which is most, pays
// nothing for it in the move of its values.
static zend_never_inline void cairo_ini_enter(cairo_local_store *in)
{
	if (in == cairo_ini_live) {
		return;
	}
	cairo_ini_moves = true;
	for (uint32_t i = 0; i < cairo_ini_count; i++) {
		if (cairo_ini_live != NULL) {
			cairo_ini_keep(&cairo_ini_live->ini[i], cairo_inis[i]);
		}
		cairo_ini_set(cairo_inis[i], in->ini[i]);
	}
	cairo_ini_moves = false;
	cairo_ini_live = in;
}

bool cairo_local_ini_moves(void)
{
	return cairo_ini_moves;
}

static void cairo_ini_free(cairo_local_store *s)
{
	for (uint32_t i = 0; i < CAIRO_LOCAL_INI_MAX; i++) {
		str_drop(&s->ini[i]);
	}
}

// s can run no more. The settings it left with PHP stay until a request
// runs next, which then has nobody to keep them for.
static void cairo_queue_dead(cairo_local_store *s)
{
	if (s == cairo_ini_live) {
		cairo_ini_live = NULL;
	}
	s->next_dead = cairo_dead;
	cairo_dead = s;
}

// Lets go of the values that wait in s, each one out of its place before its
// destructor runs, and frees their list.
static void cairo_values_free(cairo_local_store *s)
{
	for (uint32_t i = 0; i < list_count(&s->values); i++) {
		cairo_leave_property(&list_at(&s->values, i), list_at(&cairo_slot_infos, i));
		val_drop(&list_at(&s->values, i));
	}
	list_drop(&s->values);
}

// Values are freed only from PHP functions, never inside a fiber switch,
// where a destructor running PHP code could switch fibers itself.
static zend_never_inline void cairo_dead_freed(void)
{
	while (cairo_dead != NULL) {
		cairo_local_store *s = cairo_dead;
		cairo_dead = s->next_dead;
		cairo_ini_free(s);
		cairo_values_free(s);  // can run a destructor: s counts until its values are gone
		mem_drop(s);
		cairo_stores--;
	}
}

static zend_always_inline void cairo_free_dead(void)
{
	if (cairo_dead != NULL) {
		cairo_dead_freed();
	}
}

static void cairo_release(cairo_local_store *s)
{
	if (s == NULL || s == cairo_boot || --s->refs > 0) {
		return;
	}
	if (s->ended) {
		zend_hash_index_del(&cairo_requests, (zend_ulong)s->request);  // the last fiber of a request that is over
	}
	if (s == cairo_live) {
		return;  // its values are in the slots: queued when the switch moves them out
	}
	cairo_queue_dead(s);
}

// A store for a request that begins, with the one count of the request.
static zend_never_inline cairo_local_store *cairo_new_store(void)
{
	OWN_MEM(cairo_local_store, made);
	mem_new_zeroed(made, 1);
	cairo_local_store *s = &mem_at(made, 0);
	s->refs = 1;
	cairo_stores++;
	uint32_t count = list_count(&cairo_slots);
	list_reserve(&s->values, count);
	zval none;
	ZVAL_UNDEF(&none);
	for (uint32_t i = 0; i < count; i++) {
		// The boot values are in the slots while no request runs. One that
		// boot code passed by reference (sort(), a &$var) is a reference
		// still: the request gets its value, not the reference, through
		// which its writes would be every request's.
		zval *from = cairo_live == NULL ? list_at(&cairo_slots, i) : &list_at(&cairo_boot->values, i);
		ZVAL_DEREF(from);
		list_push(&s->values, none);
		val_share(&list_at(&s->values, i), from);
	}
	for (uint32_t i = 0; i < cairo_ini_count; i++) {
		// What the thread set before its first request, as for the statics,
		// or its program until now.
		if (cairo_ini_live == cairo_boot) {
			cairo_ini_keep(&cairo_boot->ini[i], cairo_inis[i]);
		}
		if (cairo_boot->ini[i] != NULL) {
			str_share(&s->ini[i], cairo_boot->ini[i]);
		}
	}
	return mem_give(made);
}

// The tests' binary defines it (test/probe/switch_fault.go) to fail at a
// fiber switch on purpose, which nothing else can make happen at a moment
// of the test's choosing; no other binary has it.
extern void cairo_switch_test_fault(void) __attribute__((weak));

static void test_fault(void *unused)
{
	(void)unused;
	cairo_switch_test_fault();
}

static zend_never_inline void cairo_fault_for_test(void)
{
	cairo_switch_guarded(test_fault, NULL);
}

// Each slot's value goes to its place in out, which is empty, and the one
// that waited in in comes to the slot. A value only changes its place: no
// count is written, nothing is freed and no code runs, which a fiber switch
// needs. The three are as long as one another, and the loop takes the
// shortest: no place past an end is touched, and nothing in a switch can
// fail for a count.
static void cairo_values_move(zval *const *slots, size_t count, zval *out, size_t out_count, zval *in, size_t in_count)
{
	count = MIN(count, MIN(out_count, in_count));
	for (size_t i = 0; i < count; i++) {
		zval *slot = slots[i];  // read once: the two swaps cannot move it
		val_swap(&out[i], slot);
		val_swap(slot, &in[i]);
	}
}

// Moves the values of the store that runs out of the slots, and those of
// next in (NULL: the boot store's, for PHP's main context, which leaves the
// settings as they are).
static void cairo_local_move(cairo_local_store *next)
{
	if (UNEXPECTED(cairo_switch_test_fault != NULL)) {
		cairo_fault_for_test();
	}
	if (next == cairo_live) {
		return;
	}
	cairo_local_store *out = cairo_running();
	cairo_local_store *in = next != NULL ? next : cairo_boot;
	if (in != out) {
		cairo_values_move(list_span(&cairo_slots), list_span(&out->values), list_span(&in->values));
		cairo_live = in != cairo_boot ? in : NULL;
		if (out != cairo_boot && out->refs == 0) {
			cairo_queue_dead(out);  // what it kept of the settings goes with it
		}
	}
	if (next != NULL && cairo_ini_count > 0) {
		cairo_ini_enter(next);
	}
}

// The memory of the code that runs from now on is billed to request.
static void cairo_memory_enter(zend_long request, const cairo_fiber_data *d)
{
	cairo_request_entry *e = request != 0 ? cairo_entry(request) : NULL;
	if (e == NULL) {
		cairo_request_memory_enter(NULL, d != NULL && d->context != NULL);
		return;
	}
	e->memory.owner = request == cairo_program ? CAIRO_MEMORY_OF_PROGRAM : CAIRO_MEMORY_OF_REQUEST;
	cairo_request_memory_enter(&e->memory, d->state.guards > 0);
}

static void cairo_values_switch(zend_fiber_context *to)
{
	if (to == EG(main_fiber_context) && cairo_state_count > 0 && cairo_states[0]->holds_code && !cairo_states[0]->empty()) {
		// The thread's loop runs with the thread's own functions and
		// classes, so the request leaves with all that it has.
		cairo_state_enter(0);
	}
	if (cairo_main_errors_test_seen != NULL && cairo_state_count > 0) {
		cairo_main_errors_check(to);
	}
	if (cairo_state_count > 0) {
		// To PHP's main context, or a fiber the app made: nothing moves.
		cairo_fiber_data *d = cairo_fiber_data_of(to);
		if (d != NULL && d->request != 0 && d->request != cairo_state_request) {
			cairo_state_enter(d->request);
		}
	}
	if (list_count(&cairo_slots) == 0 && cairo_ini_count == 0) {
		return;
	}
	cairo_fiber_data *d = cairo_fiber_data_of(to);
	cairo_local_store *next = d != NULL ? d->local : NULL;
	// A fiber that no request was bound to is one that the app's code made
	// (new Fiber): it runs with the values of the code that resumed it, as
	// a function it called would. With the boot values instead, what it
	// wrote would be where every later request starts.
	if (next == NULL && to != EG(main_fiber_context)) {
		return;
	}
	cairo_local_move(next);  // a setting that gets another value does so under the guard
}

static void cairo_local_switch(zend_fiber_context *from, zend_fiber_context *to)
{
	(void)from;
	cairo_values_switch(to);
	// Last, because memory_limit is a setting of the request's. A fiber that
	// the app made is the request's whose code resumed it.
	if (cairo_request_memory_on()) {
		const cairo_fiber_data *d = cairo_fiber_data_of(to);
		if (to == EG(main_fiber_context)) {
			cairo_request_memory_enter(NULL, false);
		} else if (d != NULL && d->context != NULL) {
			cairo_memory_enter(d->request, d);
		}
	}
}

void cairo_local_fiber_destroyed(cairo_fiber_data *d)
{
	if (cairo_state_count > 0) {
		cairo_entry_rebind(d->request, 0);
		d->request = 0;
	}
	cairo_release(d->local);
	d->local = NULL;
}

bool cairo_local_has(const zval *slot)
{
	for (uint32_t i = 0; i < list_count(&cairo_slots); i++) {
		if (list_at(&cairo_slots, i) == slot) {
			return true;
		}
	}
	return false;
}

bool cairo_static_is_shared(const zval *slot)
{
	return !cairo_local_has(slot);
}

// Whether no request has a store: a slot or a setting that came later
// would be missing in the stores there are. That is a request under way,
// one that ended and whose task still runs, and one whose values are being
// let go of just now, by a destructor that asks.
static bool cairo_local_open(void)
{
	cairo_free_dead();
	return cairo_stores == 0;
}

static void cairo_requests_table(void)
{
	if (!cairo_requests_init) {
		zend_hash_init(&cairo_requests, 64, NULL, NULL, 0);
		cairo_requests_init = true;
	}
}

bool cairo_local_ini_is(const zend_ini_entry *e)
{
	for (uint32_t i = 0; i < cairo_ini_count; i++) {
		if (cairo_inis[i] == e) {
			return true;
		}
	}
	return false;
}

void cairo_local_ini_settle(void)
{
	for (uint32_t i = 0; i < cairo_ini_count; i++) {
		if (cairo_ini_literal(cairo_inis[i])) {
			cairo_ini_copy(cairo_inis[i]);
		}
	}
}

bool cairo_local_ini_own(zend_ini_entry *e)
{
	if (cairo_local_ini_is(e)) {
		return true;
	}
	if (cairo_ini_count == CAIRO_LOCAL_INI_MAX || !cairo_local_open()) {
		return false;
	}
	cairo_inis[cairo_ini_count] = e;
	cairo_ini_keep(&cairo_boot->ini[cairo_ini_count], e);
	cairo_ini_count++;
	cairo_requests_table();
	return true;
}

// cairo_local_ini(string $name): bool. The ini setting is each request's
// own from now on: a request starts with what the setting is now, and what
// it sets ends with it. False for a setting that PHP does not have (its
// extension is not loaded) or that code may not set.
PHP_FUNCTION(cairo_local_ini)
{
	zend_string *name;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_STR(name)
	ZEND_PARSE_PARAMETERS_END();
	if (!cairo_local_open()) {
		zend_throw_error(NULL, "request-local ini settings must be registered before the server starts");
		RETURN_THROWS();
	}
	zend_ini_entry *e = zend_hash_find_ptr(EG(ini_directives), name);
	if (e == NULL || (e->modifiable & ZEND_INI_USER) == 0) {
		RETURN_FALSE;
	}
	if (!cairo_local_ini_own(e)) {
		zend_throw_error(NULL, "a thread has at most %d request-local ini settings", CAIRO_LOCAL_INI_MAX);
		RETURN_THROWS();
	}
	RETURN_TRUE;
}

// The static property of ce under name, with its declaration, or NULL once
// it threw: no such static property. Any visibility: the slot is only ever
// swapped, never read through PHP.
static zval *cairo_static_of(zend_class_entry *ce, zend_string *name, zend_property_info **info)
{
#if PHP_VERSION_ID >= 80500
	const zend_class_entry *scope = EG(fake_scope);
#else
	zend_class_entry *scope = EG(fake_scope);
#endif
	EG(fake_scope) = ce;
	zval *slot = zend_std_get_static_property_with_info(ce, name, BP_VAR_W, info);
	EG(fake_scope) = scope;
	return slot;
}

// cairo_local_register(string $class, string $property): void
PHP_FUNCTION(cairo_local_register)
{
	zend_string *class_name, *name;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_STR(class_name)
		Z_PARAM_STR(name)
	ZEND_PARSE_PARAMETERS_END();
	if (!cairo_local_open()) {
		zend_throw_error(NULL, "request-local statics must be registered before the server starts");
		RETURN_THROWS();
	}
	zend_class_entry *ce = zend_lookup_class(class_name);
	if (ce == NULL) {
		zend_throw_error(NULL, "class %s does not exist", ZSTR_VAL(class_name));
		RETURN_THROWS();
	}
	zend_property_info *info = NULL;
	zval *slot = cairo_static_of(ce, name, &info);
	if (slot == NULL) {
		RETURN_THROWS();
	}
	if (cairo_local_has(slot)) {
		return;  // already registered (a subclass shares its parent's static)
	}
	if (cairo_world_has(slot)) {
		zend_throw_error(NULL, "%s::$%s has a value per world already: register it before the first Cairo\\World is made",
			ZSTR_VAL(info->ce->name), ZSTR_VAL(name));
		RETURN_THROWS();
	}
	// Room in all three first: none of them is longer than the others when
	// there is no memory for one.
	size_t count = (size_t)list_count(&cairo_slots) + 1;
	list_reserve(&cairo_slots, count);
	list_reserve(&cairo_slot_infos, count);
	list_reserve(&cairo_boot->values, count);
	zval none;
	ZVAL_UNDEF(&none);
	list_push(&cairo_slots, slot);
	list_push(&cairo_slot_infos, info);
	list_push(&cairo_boot->values, none);
	cairo_requests_table();
}

void cairo_local_program(zend_long request)
{
	cairo_program = request;
}

static void cairo_values_bind(zend_fiber_context *ctx, zend_long request)
{
	if (cairo_state_count > 0) {
		cairo_fiber_data *d = cairo_fiber_data_for(ctx);
		if (d != NULL) {
			cairo_entry_rebind(d->request, request);
			d->request = request;
			if (ctx == EG(current_fiber_context) && request != 0 && request != cairo_state_request) {
				cairo_state_enter(request);  // the running fiber is bound anew
			}
		}
	}
	if (list_count(&cairo_slots) == 0 && cairo_ini_count == 0) {
		return;
	}
	cairo_fiber_data *d = cairo_fiber_data_for(ctx);
	if (d == NULL) {
		return;  // no memory: the fiber runs with the values of whoever resumes it
	}
	cairo_free_dead();
	cairo_local_store *s = NULL;
	if (request != 0 && request == cairo_program) {
		s = cairo_boot;
	} else if (request != 0) {
		s = zend_hash_index_find_ptr(&cairo_requests, (zend_ulong)request);
		if (s == NULL) {
			s = cairo_new_store();  // the request's reference
			s->request = request;
			zend_hash_index_add_new_ptr(&cairo_requests, (zend_ulong)request, s);
		}
		s->refs++;  // the fiber's
	}
	cairo_local_store *old = d->local;
	d->local = s;
	if (ctx == EG(current_fiber_context)) {
		// Rebinding the running fiber: move the slots to the new store now.
		cairo_local_move(s);
	}
	cairo_release(old);
}

void cairo_local_bind_fiber(zend_fiber_context *ctx, zend_long request)
{
	cairo_values_bind(ctx, request);
	if (cairo_request_memory_on() && ctx == EG(current_fiber_context)) {
		cairo_memory_enter(request, cairo_fiber_data_of(ctx));
	}
}

// What the thread has for the request goes, or stays for its fibers that run on.
static void cairo_request_over_here(zend_long request)
{
	cairo_request_entry *e = cairo_entry_count > 0 ? cairo_entry(request) : NULL;
	cairo_request_entry *tasks = e != NULL && e->fibers > 1 ? e : NULL;  // besides the fiber that ends it
	if (e != NULL) {
		e->ended = true;  // a fiber of it that runs on leaves nothing
		if (e->fibers == 0) {
			cairo_entry_remove(e);
		} else {
			cairo_entry_drop_states(e, tasks == NULL);
		}
	}
	if (cairo_state_request == request) {
		cairo_state_request = 0;
		cairo_states_leave(tasks);  // what it left in PHP's globals is nobody's
	}
	cairo_states_sweep();
	if (!cairo_requests_init) {
		return;
	}
	// The request's reference goes. A task that runs on has its own, and
	// the store stays the request's for the fibers that such a task binds
	// to it later (a task it starts), until the last of them lets go.
	cairo_local_store *s = zend_hash_index_find_ptr(&cairo_requests, (zend_ulong)request);
	if (s != NULL && !s->ended) {
		s->ended = true;
		cairo_release(s);
	}
	cairo_free_dead();
}

// cairo_local_end(int $request): ?string. The request is over: its values
// are freed once none of its fibers can run any more. Returns why a new
// thread should take this one's place: what the thread keeps for itself,
// beside its requests, has come to memory_limit, or a fatal error ended a
// script and left what its stack held. A program's own thread has no other.
PHP_FUNCTION(cairo_local_end)
{
	zend_long request;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(request)
	ZEND_PARSE_PARAMETERS_END();
	cairo_request_over_here(request);
	if (cairo_program != 0) {
		RETURN_NULL();
	}
	if (cairo_script_left_memory()) {
		RETURN_STRING("fatal_error");
	}
	if (cairo_request_memory_thread_full()) {
		RETURN_STRING("memory_limit");
	}
}

// An extension has freed the states it handed out, and what the tests'
// binary held of them for the main context (its request_shutdown, as the
// PHP request shuts down): no entry leads to one from then on. Code runs
// until the request has ended, and a fiber that it binds to one of these
// requests begins with no state. Whose state PHP's globals hold stays as it
// is, which PHP still has.
void cairo_local_states_freed(void)
{
	cairo_main_checked = false;
	memset(cairo_main_held, 0, sizeof(cairo_main_held));
	for (int b = 0; b < CAIRO_REQUEST_BUCKETS; b++) {
		while (libc_in(cairo_entries[b]) != NULL) {
			OWN_LIBC_ONE(cairo_request_entry, out);
			libc_take(out, cairo_entries[b]);
			cairo_request_memory_end(&libc_at(out).memory);
			libc_move(cairo_entries[b], libc_at(out).next);
		}
	}
	cairo_entry_count = cairo_held_count = 0;
	cairo_request_memory_forget();
}

// The stores and the lists of slots are the request's memory, which PHP
// frees with the request: freed here first, they are not what a debug build
// reports as lost, and a value that waited in a store is released as any
// other. The slots keep the values that are in them, which are the
// properties' own from now on.
void cairo_local_shutdown(void)
{
	if (!cairo_requests_init || CG(unclean_shutdown)) {
		return;  // no slot, or after a fatal error, when PHP drops the memory as it is
	}
	// PHP's main context is not destroyed as a fiber's is.
	cairo_fiber_data *d = EG(main_fiber_context) != NULL ? cairo_fiber_data_of(EG(main_fiber_context)) : NULL;
	if (d != NULL) {
		cairo_local_fiber_destroyed(d);
	}
	cairo_local_store *s;
	EACH_PTR(&cairo_requests, s) {
		if (!s->ended) {
			cairo_release(s);  // a request that did not end
		}
	}
	table_end(&cairo_requests);
	cairo_free_dead();
	if (cairo_live != NULL && cairo_live->refs == 0) {
		cairo_ini_free(cairo_live);
		list_drop(&cairo_live->values);  // they are in the slots
		mem_drop(cairo_live);
	}
	request_forget(cairo_stores);
	cairo_ini_free(cairo_boot);
	cairo_values_free(cairo_boot);  // the boot values, when a request's are in the slots
	list_drop(&cairo_slots);
	list_drop(&cairo_slot_infos);
	// PHP code still runs after this, and starts with no slot and no setting.
	request_forget(cairo_slots);
	request_forget(cairo_slot_infos);
	request_forget(cairo_requests_init);
	request_forget(cairo_boot);
	request_forget(cairo_live);
	request_forget(cairo_dead);
	request_forget(cairo_inis);
	request_forget(cairo_ini_count);
	request_forget(cairo_ini_live);
	cairo_local_request_end();
}

// The slots and the stores were the request's memory, which the layer
// forgets with it. The entries are libc's.
void cairo_local_request_end(void)
{
	cairo_local_states_freed();  // the entries of the fibers that were bound since the shutdown
	cairo_state_request = 0;
}

void cairo_fiber_local_startup(void)
{
	cairo_state_count = cairo_extensions_request_keeps(cairo_states, CAIRO_REQUEST_STATES_MAX);
	zend_observer_fiber_switch_register(cairo_local_switch);
}
