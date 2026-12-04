// The waits of an object that goes.
//
// nb_listed() goes by the PHP function that runs. An object's free handler
// runs from wherever its last reference went (unset(), the end of a
// function), so the function that runs is the app's, and what the handler
// waited for (a connection that says goodbye to its server) held the
// thread. The free handlers of a listed extension's classes are therefore
// wrapped: while one runs, the waits of its fiber are the entry's, and an
// entry that takes turns is entered first, or the object's connection where
// the entry has a gate for each. PDO's classes are every
// driver's: where a driver is listed, an object of theirs is under the
// entry of its connection's driver, as a call of its methods is.
//
// A class says how its objects are made, and only an object says which
// handlers it has: an extension sets them in its create_object. So the
// binary stands in front of create_object, and in front of the free handler
// of a table of handlers when it first sees an object with it.

#include <pthread.h>

#include <php.h>
#include <zend_exceptions.h>
#include <zend_fibers.h>
#include <zend_gc.h>

#include "nonblock.h"
#include "nonblock_each.h"
#include "nonblock_free.h"
#include "nonblock_roots.h"
#include "pending.h"

// A class or a table of handlers of a listed extension, and what the
// binary stands in front of. Never removed; written under mu, key last,
// and read without it.
typedef struct nb_wrap {
	const void *key;
	union {
		zend_object *(*create)(zend_class_entry *);
		zend_object_free_obj_t free;
	} orig;
	const struct nb_wrap *cls;   // of handlers: the class whose object first had them
	// Of a class, and written again when its extension is listed another way:
	int16_t entry;    // its extension's, or -1 while only drivers of it are listed
	bool by_driver;   // one of PDO's, of which a driver is listed
} nb_wrap;

#define NB_WRAPS 2048   // slots; half of them are used at most, so that a search ends

static nb_wrap wraps[NB_WRAPS];
static int wrap_count;
static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;

static size_t slot_of(const void *key)
{
	return ((uintptr_t)key >> 4) & (NB_WRAPS - 1);
}

static nb_wrap *wrap_of(const void *key)
{
	for (size_t i = slot_of(key);; i = (i + 1) & (NB_WRAPS - 1)) {
		const void *k = __atomic_load_n(&wraps[i].key, __ATOMIC_ACQUIRE);
		if (k == key) {
			return &wraps[i];
		}
		if (k == NULL) {
			return NULL;
		}
	}
}

// Under mu. False when the table is full: key stays as it was.
static bool wrap_add(const void *key, nb_wrap w)
{
	if (wrap_count >= NB_WRAPS / 2) {
		return false;
	}
	size_t i = slot_of(key);
	while (wraps[i].key != NULL) {
		i = (i + 1) & (NB_WRAPS - 1);
	}
	wraps[i].orig = w.orig;
	wraps[i].cls = w.cls;
	wraps[i].entry = w.entry;
	wraps[i].by_driver = w.by_driver;
	__atomic_store_n(&wraps[i].key, key, __ATOMIC_RELEASE);
	wrap_count++;
	return true;
}

// ---- the fibers of the thread that are inside a free handler ----

// On the stack of the fiber, for the length of the handler.
typedef struct freeing {
	const zend_fiber *fiber;
	const zend_execute_data *frame;   // what ran when the object went: a function that the handler calls is not the handler
	int flags;
	struct freeing *next;
} freeing;

static __thread freeing *frees;

int nb_freeing(void)
{
	for (const freeing *f = frees; f != NULL; f = f->next) {
		if (f->fiber == EG(active_fiber) && f->frame == EG(current_execute_data)) {
			return f->flags;
		}
	}
	return 0;
}

static void freed(const freeing *me)
{
	for (freeing **f = &frees; *f != NULL; f = &(*f)->next) {
		if (*f == me) {
			*f = me->next;
			return;
		}
	}
}

// The collector frees what it found with its buffer half done, and from
// PHP 8.4 on it lets fibers switch meanwhile: an object that it frees waits
// with the thread, as before. Its own status costs a reading of the clock,
// so the binary stands in front of it and counts.
static int (*collect)(void);
static __thread int collecting;

static int nb_collect(void)
{
	collecting++;
	int found = collect();
	collecting--;
	return found;
}

void nb_free_startup(void)
{
	collect = gc_collect_cycles;
	gc_collect_cycles = nb_collect;
}

// The stacks of the request's fibers go with it, and a collection that a
// fatal error ended never came back.
void nb_free_request_end(void)
{
	frees = NULL;
	collecting = 0;
}

// Whether the fiber that frees an object may wait in it: not one that is
// being unwound for good (PHP lets it suspend no more), and not where PHP
// lets no fiber switch.
static bool may_wait(void)
{
	const zend_fiber *fiber = EG(active_fiber);
	if (fiber == NULL || (fiber->flags & ZEND_FIBER_FLAG_DESTROYED) || zend_fiber_switch_blocked()) {
		return false;
	}
	const zend_object *thrown = EG(exception);
	return collecting == 0 && (thrown == NULL || (!zend_is_unwind_exit(thrown) && !zend_is_graceful_exit(thrown)));
}

// The entry that an object of class cls is under on this thread, or -1.
static int entry_for(const nb_wrap *cls, zend_object *obj)
{
	int entry = __atomic_load_n(&cls->by_driver, __ATOMIC_RELAXED) ? nb_pdo_entry(obj) : -1;
	return entry >= 0 ? entry : __atomic_load_n(&cls->entry, __ATOMIC_RELAXED);
}

// The free handler of every object of a listed extension that has one.
static void nb_free(zend_object *obj)
{
	const nb_wrap *w = wrap_of(obj->handlers);
	int entry = may_wait() ? entry_for(w->cls, obj) : -1;
	int flags = entry >= 0 ? nb_flags_of(entry) : 0;
	if (flags == 0) {
		w->orig.free(obj);
		nb_root_forget(obj);
		return;
	}
	cairo_pending pending = cairo_pending_aside();
	// A fiber whose context ended at the gate frees its object all the
	// same, as before: its waits hold the thread, so no other fiber runs.
	const void *conn = flags & NB_EACH ? nb_each_object(obj) : NULL;
	bool gated = conn != NULL || nb_gated(entry);
	bool turn = conn != NULL ? nb_each_enter(conn) == NB_EACH_IN : gated && nb_enter(entry);
	freeing me = {EG(active_fiber), EG(current_execute_data), flags, frees};
	if (turn || !gated) {
		frees = &me;
	}
	w->orig.free(obj);
	nb_root_forget(obj);
	freed(&me);
	if (turn && conn != NULL) {
		nb_each_leave(conn);
	} else if (turn) {
		nb_leave(entry);
	}
	cairo_pending_back(pending);
}

// ---- finding the handlers ----

// The table of handlers is the extension's own, which it filled when it
// started: PHP's std_object_handlers is the one that cannot be written.
static void wrap_handlers(const zend_object_handlers *handlers, const nb_wrap *cls)
{
	pthread_mutex_lock(&mu);
	if (handlers->free_obj != nb_free
		&& wrap_add(handlers, (nb_wrap){.orig.free = handlers->free_obj, .cls = cls})) {
		__atomic_store_n(&((zend_object_handlers *)handlers)->free_obj, nb_free, __ATOMIC_RELEASE);
	}
	pthread_mutex_unlock(&mu);
}

// The create_object of every class of a listed extension that has one, and
// of the classes that extend them.
static zend_object *nb_create(zend_class_entry *ce)
{
	const nb_wrap *w = NULL;
	for (const zend_class_entry *c = ce; c != NULL && w == NULL; c = c->parent) {
		w = wrap_of(c);
	}
	ZEND_ASSERT(w != NULL);  // only a wrapped class, or one that extends it, has this create_object
	zend_object *obj = w->orig.create(ce);
	if (obj != NULL && obj->handlers != &std_object_handlers) {
		zend_object_free_obj_t free = __atomic_load_n(&obj->handlers->free_obj, __ATOMIC_ACQUIRE);
		if (free != nb_free && free != zend_object_std_dtor) {
			wrap_handlers(obj->handlers, w);
		}
	}
	return obj;
}

// Under mu: puts the binary in front of how class ce makes its objects, or
// adds to what its wrap says when it is there already (PDO, listed whole
// and by a driver).
static void wrap_class(zend_class_entry *ce, int entry)
{
	bool by_driver = entry == NB_BY_DRIVER;
	nb_wrap *w = wrap_of(ce);
	if (w != NULL) {
		if (by_driver) {
			__atomic_store_n(&w->by_driver, true, __ATOMIC_RELAXED);
		} else {
			__atomic_store_n(&w->entry, (int16_t)entry, __ATOMIC_RELAXED);
		}
		return;
	}
	nb_wrap add = {
		.orig.create = ce->create_object,
		.entry = by_driver ? -1 : (int16_t)entry,
		.by_driver = by_driver,
	};
	if (ce->create_object != nb_create && wrap_add(ce, add)) {
		__atomic_store_n(&ce->create_object, nb_create, __ATOMIC_RELEASE);
	}
}

void nb_free_mark(const zend_module_entry *m, int entry)
{
	zend_class_entry *ce;
	pthread_mutex_lock(&mu);
	ZEND_HASH_MAP_FOREACH_PTR(CG(class_table), ce) {
		if (ce->type == ZEND_INTERNAL_CLASS && ce->info.internal.module == m && ce->create_object != NULL) {
			wrap_class(ce, entry);
		}
	} ZEND_HASH_FOREACH_END();
	// A class of another extension that extends one of m's (Pdo\Pgsql)
	// makes its objects as that one did when PHP registered it.
	ZEND_HASH_MAP_FOREACH_PTR(CG(class_table), ce) {
		if (ce->type == ZEND_INTERNAL_CLASS && ce->info.internal.module != m) {
			nb_free_copy(ce);
		}
	} ZEND_HASH_FOREACH_END();
	pthread_mutex_unlock(&mu);
}

void nb_free_copy(zend_class_entry *ce)
{
	if (ce->create_object == NULL || ce->create_object == nb_create) {
		return;
	}
	for (const zend_class_entry *p = ce->parent; p != NULL; p = p->parent) {
		const nb_wrap *w = wrap_of(p);
		if (w != NULL && w->orig.create == ce->create_object) {
			__atomic_store_n(&ce->create_object, nb_create, __ATOMIC_RELEASE);
			return;
		}
	}
}
