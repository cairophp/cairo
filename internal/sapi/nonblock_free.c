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
//
// That table is the extension's, written once as it starts. One that is
// written again for every object (phpredis fills its table in create_object:
// a copy of PHP's own, then its offset and its free handler) is no table to
// read: a thread that frees an object while another makes one finds PHP's
// free handler and no offset, and frees memory that was never allocated.
// The objects of such a class get a copy of the table that the binary owns,
// and nothing reads the extension's any more (first_object()).

#include <pthread.h>

#include <php.h>
#include <zend_exceptions.h>
#include <zend_fibers.h>
#include <zend_gc.h>

#include "hooks.h"
#include "nonblock.h"
#include "nonblock_each.h"
#include "nonblock_free.h"
#include "nonblock_roots.h"
#include "pending.h"
#include "own.h"

// A class or a table of handlers of a listed extension, and what the
// binary stands in front of. Never removed; written under mu, key last,
// and read without it.
typedef union {
	zend_object *(*create)(zend_class_entry *);
	zend_object_free_obj_t free_obj;
} nb_orig;

LIBC_SLOT(zend_object_handlers, nb_handlers);

typedef struct nb_wrap {
	const void *key;
	nb_orig orig;
	const struct nb_wrap *cls;   // of handlers: the class whose object first had them
	// Of a class, once its first object was made (made, written last):
	const zend_object_handlers *theirs;   // the table that its extension writes for every object,
	nb_handlers own;                      // and the copy that its objects have instead, for the life of the process
	uint8_t made;
	// Of a class, and written again when its extension is listed another way:
	int16_t entry;    // its extension's, or -1 while only drivers of it are listed
	bool by_driver;   // one of PDO's, of which a driver is listed
} nb_wrap;

// made: how the objects of a class come to the binary's free handler.
enum {
	NB_UNSEEN,     // no object yet
	NB_IN_PLACE,   // written into the extension's table, or by wrap_handlers() for a table that turns up later
	NB_OWN_COPY,   // in the copy that an object with the table theirs gets
};

#define NB_WRAPS 2048   // slots; half of them are used at most, so that a search ends

static nb_wrap wraps[NB_WRAPS];
static int wrap_count;
static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;
// Held while the first object of a class is made. Recursive: a
// create_object may make an object of another class.
static pthread_mutex_t first;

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

// Under mu: a wrap of a table of handlers (cls: the class whose object had
// it) or of a class (cls is NULL). False when the table is full: key stays
// as it was.
static bool wrap_add(const void *key, nb_orig orig, const nb_wrap *cls, int16_t entry, bool by_driver)
{
	if (wrap_count >= NB_WRAPS / 2) {
		return false;
	}
	size_t i = slot_of(key);
	while (wraps[i].key != NULL) {
		i = (i + 1) & (NB_WRAPS - 1);
	}
	wraps[i].orig = orig;
	wraps[i].cls = cls;
	wraps[i].entry = entry;
	wraps[i].by_driver = by_driver;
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

bool cairo_hook_collecting(void)
{
	return collecting > 0 && (zend_fiber_switch_blocked() || !cairo_fiber_parks());
}

void nb_free_startup(void)
{
	collect = gc_collect_cycles;
	gc_collect_cycles = nb_collect;
	pthread_mutexattr_t attr;
	pthread_mutexattr_init(&attr);
	pthread_mutexattr_settype(&attr, PTHREAD_MUTEX_RECURSIVE);
	pthread_mutex_init(&first, &attr);
	pthread_mutexattr_destroy(&attr);
}

// The fibers that still waited in a handler never run again and their stacks
// are freed, and a collection that a fatal error ended never came back.
void nb_free_stacks_freed(void)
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
		w->orig.free_obj(obj);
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
	// me is on this fiber's stack, and a fatal error on the way has PHP free
	// the stack while code of the app still runs: it is taken off first.
	zend_try {
		w->orig.free_obj(obj);
	} zend_catch {
		freed(&me);
		zend_bailout();
	} zend_end_try();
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
// started: PHP's std_object_handlers is the one that cannot be written. A
// table that is known and has the extension's handler again was written
// anew: the binary goes back in front, and the table is listed once.
static void wrap_handlers(const zend_object_handlers *handlers, const nb_wrap *cls)
{
	pthread_mutex_lock(&mu);
	if (handlers->free_obj != nb_free
		&& (wrap_of(handlers) != NULL || wrap_add(handlers, (nb_orig){.free_obj = handlers->free_obj}, cls, 0, false))) {
		// unsafe: the table is the extension's own variable, which it filled
		// as it started; an object points to it as const.
		zend_object_handlers *theirs = unsafe_not_const(handlers);
		__atomic_store_n(&theirs->free_obj, nb_free, __ATOMIC_RELEASE);
	}
	pthread_mutex_unlock(&mu);
}

// Whether an object has a free handler of its extension's that the binary
// is not yet in front of.
static bool frees_itself(const zend_object *obj)
{
	if (obj->handlers == &std_object_handlers) {
		return false;
	}
	zend_object_free_obj_t theirs = __atomic_load_n(&obj->handlers->free_obj, __ATOMIC_ACQUIRE);
	return theirs != nb_free && theirs != zend_object_std_dtor;
}

// Under first, with the extension's table as the extension filled it: the
// copy of it that the objects of class w get from now on. False with no
// memory or no room for it: the class stays as it is. A class has one copy:
// a create_object that makes another object of its class comes here again
// while the first call is on its way, and objects have the copy by then.
static bool own_copy(nb_wrap *w, const zend_object_handlers *theirs)
{
	if (libc_in(w->own) != NULL) {
		return w->theirs == theirs;
	}
	OWN_LIBC_ONE(zend_object_handlers, own);
	if (!libc_one(own)) {
		return false;
	}
	libc_at(own) = *theirs;
	libc_at(own).free_obj = nb_free;
	pthread_mutex_lock(&mu);
	bool added = wrap_add(&libc_at(own), (nb_orig){.free_obj = theirs->free_obj}, w, 0, false);
	pthread_mutex_unlock(&mu);
	if (!added) {
		return false;
	}
	w->theirs = theirs;
	libc_keep(w->own, own);
	return true;
}

// An object of class ce as its extension makes it, with the one count that
// PHP gives a new object.
static zend_object *made_by(const nb_wrap *w, zend_class_entry *ce)
{
	return w->orig.create(ce);
}
// unsafe: a create_object returns a new object with its one count, or NULL.
MAKES_OBJ(made_by);

// The first object of class w, made with no other thread making one, and
// a second one beside it, which goes at once: when making that one took the
// binary's free handler out of the extension's table again, the extension
// writes its table for every object.
static zend_object *first_object(nb_wrap *w, zend_class_entry *ce)
{
	pthread_mutex_lock(&first);
	if (__atomic_load_n(&w->made, __ATOMIC_ACQUIRE) != NB_UNSEEN) {
		pthread_mutex_unlock(&first);
		return NULL;
	}
	zend_object *obj = NULL;
	OWN_OBJ(second);
	uint8_t made = NB_IN_PLACE;
	zend_try {
		obj = w->orig.create(ce);
		if (obj != NULL && EG(exception) == NULL && frees_itself(obj)) {
			const zend_object_handlers *theirs = obj->handlers;
			wrap_handlers(theirs, w);
			obj_new(&second, made_by, w, ce);
			if (obj_of(&second) != NULL && obj_of(&second)->handlers == theirs && theirs->free_obj != nb_free && own_copy(w, theirs)) {
				obj->handlers = libc_in(w->own);
				made = NB_OWN_COPY;
			}
		}
	} zend_catch {
		// The extension ran out of memory: PHP's jump would leave every
		// other thread waiting for the lock. The next object is the first.
		pthread_mutex_unlock(&first);
		zend_bailout();
	} zend_end_try();
	if (obj != NULL) {
		__atomic_store_n(&w->made, made, __ATOMIC_RELEASE);
	}
	pthread_mutex_unlock(&first);
	if (obj_of(&second) != NULL) {
		// Never constructed, so it has no destructor to run. It goes outside
		// the lock: its free handler may be the binary's, which can wait.
		if (made == NB_OWN_COPY) {
			obj_of(&second)->handlers = libc_in(w->own);
		}
		zend_object_store_ctor_failed(obj_of(&second));
		obj_drop(&second);
	}
	return obj;
}

// The create_object of every class of a listed extension that has one, and
// of the classes that extend them.
static zend_object *nb_create(zend_class_entry *ce)
{
	nb_wrap *w = NULL;
	for (const zend_class_entry *c = ce; c != NULL && w == NULL; c = c->parent) {
		w = wrap_of(c);
	}
	ZEND_ASSERT(w != NULL);  // only a wrapped class, or one that extends it, has this create_object
	uint8_t made = __atomic_load_n(&w->made, __ATOMIC_ACQUIRE);
	if (made == NB_UNSEEN) {
		zend_object *obj = first_object(w, ce);
		if (obj != NULL || EG(exception) != NULL) {
			return obj;
		}
		made = __atomic_load_n(&w->made, __ATOMIC_ACQUIRE);   // another thread made the first one meanwhile
	}
	zend_object *obj = w->orig.create(ce);
	if (obj == NULL) {
		return NULL;
	}
	if (made == NB_OWN_COPY && obj->handlers == w->theirs) {
		obj->handlers = libc_in(w->own);
	} else if (frees_itself(obj)) {
		wrap_handlers(obj->handlers, w);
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
	int16_t under = by_driver ? -1 : (int16_t)entry;
	if (ce->create_object != nb_create && wrap_add(ce, (nb_orig){.create = ce->create_object}, NULL, under, by_driver)) {
		__atomic_store_n(&ce->create_object, nb_create, __ATOMIC_RELEASE);
	}
}

void nb_free_mark(const zend_module_entry *m, int entry)
{
	zend_class_entry *ce;
	pthread_mutex_lock(&mu);
	EACH_PTR(CG(class_table), ce) {
		// An interface makes no objects: PHP has its interface_gets_implemented
		// where a class has its create_object.
		if (ce->type == ZEND_INTERNAL_CLASS && ce->info.internal.module == m
		    && !(ce->ce_flags & ZEND_ACC_INTERFACE) && ce->create_object != NULL) {
			wrap_class(ce, entry);
		}
	}
	// A class of another extension that extends one of m's (Pdo\Pgsql)
	// makes its objects as that one did when PHP registered it.
	EACH_PTR(CG(class_table), ce) {
		if (ce->type == ZEND_INTERNAL_CLASS && ce->info.internal.module != m) {
			nb_free_copy(ce);
		}
	}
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
