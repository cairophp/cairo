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
// bound to it, so it lives as long as any of its fibers.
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
#include "switch_guard.h"
#include "worlds.h"

// The ini settings a thread can have registered: each costs every switch
// between two requests a comparison.
#define CAIRO_LOCAL_INI_MAX 8

typedef struct cairo_local_store {
	uint32_t refs;
	zval *values;  // one per slot; UNDEF while its request runs
	// What each registered ini setting was when the request last ran (NULL:
	// what PHP started the thread with), read when another request ran next.
	zend_string *ini[CAIRO_LOCAL_INI_MAX];
	struct cairo_local_store *next_dead;
} cairo_local_store;

// All per thread, in the memory of its PHP request: each PHP request registers
// its slots when it runs server.php (cairo_local_request_end() forgets them).
static __thread zval **cairo_slots;  // the static properties
static __thread zend_property_info **cairo_slot_infos;  // their declarations, for their types
static __thread uint32_t cairo_slot_count;
static __thread HashTable cairo_requests;  // request id -> its store, until cairo_local_end()
static __thread bool cairo_requests_init;
static __thread cairo_local_store cairo_boot;
static __thread cairo_local_store *cairo_live;  // whose values are in the slots; NULL: the boot store
static __thread cairo_local_store *cairo_dead;  // unreferenced, freed at the next safe point
static __thread zend_ini_entry *cairo_inis[CAIRO_LOCAL_INI_MAX];  // the registered ini settings
static __thread uint32_t cairo_ini_count;
static __thread cairo_local_store *cairo_ini_live;  // whose settings PHP has now; NULL: nobody's that still runs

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
// makes them. What an entry's states point to is the extension's, which
// frees it as the PHP request shuts down, so the thread forgets the entries
// then (cairo_local_states_freed()) and frees nothing of theirs.
#define CAIRO_REQUEST_STATES_MAX 4
#define CAIRO_REQUEST_BUCKETS 256
static const cairo_request_keeps *cairo_states[CAIRO_REQUEST_STATES_MAX];
static int cairo_state_count;

typedef struct cairo_request_entry {
	zend_long request;
	uint32_t fibers;   // bound to the request
	bool ended;
	bool held;         // its states wait for it to run again
	void *states[CAIRO_REQUEST_STATES_MAX];
	struct cairo_request_entry *next;
} cairo_request_entry;
static __thread cairo_request_entry *cairo_entries[CAIRO_REQUEST_BUCKETS];
static __thread uint32_t cairo_entry_count;
static __thread uint32_t cairo_held_count;      // entries whose states wait
static __thread zend_long cairo_state_request;   // whose is in PHP's globals; 0: nobody's

static cairo_request_entry **cairo_bucket(zend_long request)
{
	return &cairo_entries[(zend_ulong)request & (CAIRO_REQUEST_BUCKETS - 1)];
}

static cairo_request_entry *cairo_entry(zend_long request)
{
	for (cairo_request_entry *e = *cairo_bucket(request); e != NULL; e = e->next) {
		if (e->request == request) {
			return e;
		}
	}
	return NULL;
}

static void cairo_entry_drop_states(cairo_request_entry *e)
{
	if (!e->held) {
		return;
	}
	for (int i = 0; i < cairo_state_count; i++) {
		if (e->states[i] != NULL) {
			cairo_states[i]->drop(e->states[i]);
			e->states[i] = NULL;
		}
	}
	e->held = false;
	cairo_held_count--;
}

static void cairo_entry_remove(cairo_request_entry *e)
{
	cairo_entry_drop_states(e);
	for (cairo_request_entry **at = cairo_bucket(e->request); *at != NULL; at = &(*at)->next) {
		if (*at == e) {
			*at = e->next;
			break;
		}
	}
	free(e);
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
		if (e == NULL && (e = calloc(1, sizeof(*e))) != NULL) {
			e->request = request;
			e->next = *cairo_bucket(request);
			*cairo_bucket(request) = e;
			cairo_entry_count++;
		}
		// With no memory for an entry, the request keeps no state over a switch.
		if (e != NULL) {
			e->fibers++;
		}
	}
	cairo_request_entry *o = old != 0 ? cairo_entry(old) : NULL;
	if (o != NULL && o->fibers > 0 && --o->fibers == 0 && o->ended) {
		cairo_entry_remove(o);
	}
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
	for (int i = 0; i < cairo_state_count; i++) {
		if (cairo_states[i]->empty()) {
			continue;
		}
		void *state = cairo_states[i]->take();
		if (state == NULL) {
			continue;
		}
		if (!looked) {
			out = cairo_state_request != 0 ? cairo_entry(cairo_state_request) : NULL;
			if (out != NULL && out->ended) {
				out = NULL;  // a task that outlived its request: nobody's
			}
			looked = true;
		}
		if (out == NULL) {
			cairo_states[i]->drop(state);  // nobody's: a request that ended, or the thread's own code
			continue;
		}
		if (!out->held) {
			out->held = true;
			cairo_held_count++;
		} else if (out->states[i] != NULL) {
			cairo_states[i]->drop(out->states[i]);
		}
		out->states[i] = state;
	}
	cairo_request_entry *in = cairo_held_count > 0 ? cairo_entry(request) : NULL;
	if (in != NULL && in->held) {
		for (int i = 0; i < cairo_state_count; i++) {
			if (in->states[i] != NULL) {
				cairo_states[i]->give(in->states[i]);
				in->states[i] = NULL;
			}
		}
		in->held = false;
		cairo_held_count--;
	}
	cairo_state_request = request;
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

static void cairo_main_errors_check(zend_fiber_context *to)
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
	return cairo_live != NULL ? cairo_live : &cairo_boot;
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

// What the setting is now, for a store to keep: a value that was set while
// the thread ran is a string of this thread's. One that was never set is
// PHP's own, which every thread shares: nobody counts a reference to it.
static zend_string *cairo_ini_now(const zend_ini_entry *e)
{
	return e->modified && e->value != NULL ? zend_string_copy(e->value) : NULL;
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

// A fiber of the request of in runs next: PHP gets its ini settings, and
// the request that ran before keeps what PHP had.
static void cairo_ini_enter(cairo_local_store *in)
{
	if (in == cairo_ini_live) {
		return;
	}
	for (uint32_t i = 0; i < cairo_ini_count; i++) {
		if (cairo_ini_live != NULL) {
			zend_string *was = cairo_ini_live->ini[i];
			cairo_ini_live->ini[i] = cairo_ini_now(cairo_inis[i]);
			if (was != NULL) {
				zend_string_release(was);
			}
		}
		cairo_ini_set(cairo_inis[i], in->ini[i]);
	}
	cairo_ini_live = in;
}

static void cairo_ini_free(cairo_local_store *s)
{
	for (uint32_t i = 0; i < cairo_ini_count; i++) {
		if (s->ini[i] != NULL) {
			zend_string_release(s->ini[i]);
			s->ini[i] = NULL;
		}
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

// Values are freed only from PHP functions, never inside a fiber switch,
// where a destructor running PHP code could switch fibers itself.
static void cairo_free_dead(void)
{
	while (cairo_dead != NULL) {
		cairo_local_store *s = cairo_dead;
		cairo_dead = s->next_dead;
		cairo_ini_free(s);
		for (uint32_t i = 0; i < cairo_slot_count; i++) {
			cairo_leave_property(&s->values[i], cairo_slot_infos[i]);
			zval_ptr_dtor(&s->values[i]);
		}
		efree(s->values);
		efree(s);
	}
}

static void cairo_release(cairo_local_store *s)
{
	if (s == NULL || --s->refs > 0) {
		return;
	}
	if (s == cairo_live) {
		return;  // its values are in the slots: queued when the switch moves them out
	}
	cairo_queue_dead(s);
}

static cairo_local_store *cairo_new_store(void)
{
	cairo_local_store *s = emalloc(sizeof(*s));
	s->refs = 1;
	s->next_dead = NULL;
	s->values = safe_emalloc(cairo_slot_count, sizeof(zval), 0);
	for (uint32_t i = 0; i < cairo_slot_count; i++) {
		// The boot values are in the slots while no request runs. One that
		// boot code passed by reference (sort(), a &$var) is a reference
		// still: the request gets its value, not the reference, through
		// which its writes would be every request's.
		ZVAL_COPY_DEREF(&s->values[i], cairo_live == NULL ? cairo_slots[i] : &cairo_boot.values[i]);
	}
	memset(s->ini, 0, sizeof(s->ini));
	for (uint32_t i = 0; i < cairo_ini_count; i++) {
		// What the thread set before its first request, as for the statics.
		s->ini[i] = cairo_boot.ini[i] != NULL ? zend_string_copy(cairo_boot.ini[i]) : NULL;
	}
	return s;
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

// Moves the values of the store that runs out of the slots, and those of
// next (NULL: the boot store) in.
static void cairo_local_move(cairo_local_store *next)
{
	if (cairo_switch_test_fault != NULL) {
		cairo_switch_guarded(test_fault, NULL);
	}
	if (next == cairo_live) {
		return;
	}
	cairo_local_store *out = cairo_running();
	cairo_local_store *in = next != NULL ? next : &cairo_boot;
	for (uint32_t i = 0; i < cairo_slot_count; i++) {
		ZVAL_COPY_VALUE(&out->values[i], cairo_slots[i]);
		ZVAL_COPY_VALUE(cairo_slots[i], &in->values[i]);
		ZVAL_UNDEF(&in->values[i]);
	}
	cairo_live = next;
	if (next != NULL && cairo_ini_count > 0) {
		cairo_ini_enter(next);
	}
	if (out != &cairo_boot && out->refs == 0) {
		cairo_queue_dead(out);
	}
}

static void cairo_local_switch(zend_fiber_context *from, zend_fiber_context *to)
{
	(void)from;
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
	if (cairo_slot_count == 0 && cairo_ini_count == 0) {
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
	for (uint32_t i = 0; i < cairo_slot_count; i++) {
		if (cairo_slots[i] == slot) {
			return true;
		}
	}
	return false;
}

// Whether the thread has served no request yet: a slot or a setting that
// came later would be missing in the stores of the requests under way.
static bool cairo_local_open(void)
{
	return cairo_live == NULL && !(cairo_requests_init && zend_hash_num_elements(&cairo_requests) > 0);
}

static void cairo_requests_table(void)
{
	if (!cairo_requests_init) {
		zend_hash_init(&cairo_requests, 64, NULL, NULL, 0);
		cairo_requests_init = true;
	}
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
	for (uint32_t i = 0; i < cairo_ini_count; i++) {
		if (cairo_inis[i] == e) {
			RETURN_TRUE;
		}
	}
	if (cairo_ini_count == CAIRO_LOCAL_INI_MAX) {
		zend_throw_error(NULL, "a thread has at most %d request-local ini settings", CAIRO_LOCAL_INI_MAX);
		RETURN_THROWS();
	}
	cairo_inis[cairo_ini_count] = e;
	cairo_boot.ini[cairo_ini_count] = cairo_ini_now(e);
	cairo_ini_count++;
	cairo_requests_table();
	RETURN_TRUE;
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
	// Any visibility: the slot is only ever swapped, never read through PHP.
	// Not const before PHP 8.5: the cast lets it go back where it came from.
	zend_class_entry *scope = (zend_class_entry *) EG(fake_scope);
	EG(fake_scope) = ce;
	zend_property_info *info = NULL;
	zval *slot = zend_std_get_static_property_with_info(ce, name, BP_VAR_W, &info);
	EG(fake_scope) = scope;
	if (slot == NULL) {
		RETURN_THROWS();  // it threw: no such static property
	}
	if (cairo_local_has(slot)) {
		return;  // already registered (a subclass shares its parent's static)
	}
	if (cairo_world_has(slot)) {
		zend_throw_error(NULL, "%s::$%s has a value per world already: register it before the first Cairo\\World is made",
			ZSTR_VAL(info->ce->name), ZSTR_VAL(name));
		RETURN_THROWS();
	}
	cairo_slots = safe_erealloc(cairo_slots, cairo_slot_count + 1, sizeof(zval *), 0);
	cairo_slots[cairo_slot_count] = slot;
	cairo_slot_infos = safe_erealloc(cairo_slot_infos, cairo_slot_count + 1, sizeof(zend_property_info *), 0);
	cairo_slot_infos[cairo_slot_count] = info;
	cairo_boot.values = safe_erealloc(cairo_boot.values, cairo_slot_count + 1, sizeof(zval), 0);
	ZVAL_UNDEF(&cairo_boot.values[cairo_slot_count]);
	cairo_slot_count++;
	cairo_requests_table();
}

void cairo_local_bind_fiber(zend_fiber_context *ctx, zend_long request)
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
	if (cairo_slot_count == 0 && cairo_ini_count == 0) {
		return;
	}
	cairo_fiber_data *d = cairo_fiber_data_for(ctx);
	if (d == NULL) {
		return;  // no memory: the fiber runs with the values of whoever resumes it
	}
	cairo_free_dead();
	cairo_local_store *s = NULL;
	if (request != 0) {
		s = zend_hash_index_find_ptr(&cairo_requests, (zend_ulong)request);
		if (s == NULL) {
			s = cairo_new_store();  // the request's reference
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

// cairo_local_end(int $request): void. The request is over: its values
// are freed once none of its fibers can run any more.
PHP_FUNCTION(cairo_local_end)
{
	zend_long request;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(request)
	ZEND_PARSE_PARAMETERS_END();
	cairo_request_entry *e = cairo_entry_count > 0 ? cairo_entry(request) : NULL;
	if (e != NULL) {
		e->ended = true;  // a fiber of it that runs on leaves nothing
		if (e->fibers == 0) {
			cairo_entry_remove(e);
		} else {
			cairo_entry_drop_states(e);
		}
	}
	if (cairo_state_request == request) {
		cairo_state_request = 0;  // what it left in PHP's globals is nobody's: dropped at the next move
	}
	if (!cairo_requests_init) {
		return;
	}
	cairo_local_store *s = zend_hash_index_find_ptr(&cairo_requests, (zend_ulong)request);
	if (s != NULL) {
		zend_hash_index_del(&cairo_requests, (zend_ulong)request);
		cairo_release(s);
	}
	cairo_free_dead();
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
		while (cairo_entries[b] != NULL) {
			cairo_request_entry *e = cairo_entries[b];
			cairo_entries[b] = e->next;
			free(e);
		}
	}
	cairo_entry_count = cairo_held_count = 0;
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
	ZEND_HASH_FOREACH_PTR(&cairo_requests, s) {
		cairo_release(s);  // a request that did not end
	} ZEND_HASH_FOREACH_END();
	zend_hash_destroy(&cairo_requests);
	cairo_free_dead();
	if (cairo_live != NULL && cairo_live->refs == 0) {
		cairo_ini_free(cairo_live);
		efree(cairo_live->values);  // they are in the slots
		efree(cairo_live);
	}
	cairo_ini_free(&cairo_boot);
	for (uint32_t i = 0; i < cairo_slot_count; i++) {
		// The boot values, when a request's are in the slots.
		cairo_leave_property(&cairo_boot.values[i], cairo_slot_infos[i]);
		zval_ptr_dtor(&cairo_boot.values[i]);
	}
	efree(cairo_boot.values);
	efree(cairo_slots);
	efree(cairo_slot_infos);
	cairo_local_request_end();
}

void cairo_local_request_end(void)
{
	cairo_local_states_freed();  // the entries of the fibers that were bound since the shutdown
	cairo_state_request = 0;
	cairo_slots = NULL;
	cairo_slot_infos = NULL;
	cairo_slot_count = 0;
	cairo_requests_init = false;
	cairo_boot = (cairo_local_store){0};
	cairo_live = cairo_dead = NULL;
	cairo_ini_count = 0;
	cairo_ini_live = NULL;
}

void cairo_fiber_local_startup(void)
{
	cairo_state_count = cairo_extensions_request_keeps(cairo_states, CAIRO_REQUEST_STATES_MAX);
	zend_observer_fiber_switch_register(cairo_local_switch);
}
