// Cairo\Sync\Mutex and Cairo\Sync\Semaphore in C. See sync_semaphore.h.

#include <stddef.h>
#include <stdint.h>
#include <stdio.h>

#include <php.h>
#include <zend_exceptions.h>
#include <zend_fibers.h>
#include <zend_interfaces.h>
#include <ext/spl/spl_exceptions.h>

#include "sync_semaphore.h"
#include "fibers.h"
#include "parked.h"
#include "under.h"
#include "own.h"

#define PARKED 1  // Waits::PARKED: what the fiber waits in, for its request's probe

// What one task holds of a semaphore.
typedef struct {
	zend_object *context;  // the task's own Cairo\Context, a reference: NULL for code that has none
	zend_long n;
} hold;

// A fiber that waits for permits. In the request's memory and not on its
// fiber's stack: a semaphore lists it, and PHP code can reach a semaphore
// after a fatal error took the stacks.
typedef struct waiter {
	struct waiter *next, *prev;
	zend_long id;          // of its wait (parked.h)
	zend_long n;
	zend_object *context;  // whose the permits will be: borrowed from the frame that waits
	bool granted;
} waiter;

typedef struct semaphore {
	zend_long permits, free;
	LIST(hold) holds;             // who holds the permits that are not free
	waiter *first, *last;         // the waits, the longest first
	struct semaphore *next, *prev;  // among those of the thread that something is held of
	bool listed, mutex;
	zend_object std;
} semaphore;

static zend_object_handlers handlers;
static zend_class_entry *mutex_class;

#define semaphore_of(obj) ((semaphore *)((char *)(obj) - offsetof(semaphore, std)))
#define THIS_SEMAPHORE semaphore_of(Z_OBJ_P(ZEND_THIS))

// The thread's semaphores that something is held of, for the end of a task:
// each is on it from its first hold to the end of its last, and leaves it
// before it is freed.
REQUEST_PTR(semaphore *, holding);

static void list(semaphore *s)
{
	s->prev = NULL;
	s->next = holding;
	if (holding != NULL) {
		holding->prev = s;
	}
	holding = s;
	s->listed = true;
}

static void unlist(semaphore *s)
{
	if (!s->listed) {
		return;
	}
	*(s->prev != NULL ? &s->prev->next : &holding) = s->next;
	if (s->next != NULL) {
		s->next->prev = s->prev;
	}
	s->listed = false;
}

static void enqueue(semaphore *s, waiter *w)
{
	w->next = NULL;
	w->prev = s->last;
	*(s->last != NULL ? &s->last->next : &s->first) = w;
	s->last = w;
}

static void dequeue(semaphore *s, waiter *w)
{
	*(w->prev != NULL ? &w->prev->next : &s->first) = w->next;
	*(w->next != NULL ? &w->next->prev : &s->last) = w->prev;
}

// Notes n permits more as context's. Before the count of free permits
// changes: it can need memory, and a fatal error for want of it leaves the
// semaphore as it was.
static void note(semaphore *s, zend_object *context, zend_long n)
{
	uint32_t count = list_count(&s->holds);
	for (uint32_t i = 0; i < count; i++) {
		if (list_at(&s->holds, i).context == context) {
			list_at(&s->holds, i).n += n;
			return;
		}
	}
	list_push(&s->holds, ((hold){NULL, n}));
	if (context != NULL) {
		obj_share(&list_at(&s->holds, count).context, context);
	}
	if (!s->listed) {
		list(s);
	}
}

// Takes up to most permits off what `of` holds, or off what anyone holds:
// how many. The permits are neither free nor anyone's after it.
static zend_long taken(semaphore *s, zend_object *of, bool anyones, zend_long most)
{
	zend_long got = 0;
	for (uint32_t i = 0; i < list_count(&s->holds) && got < most;) {
		if (!anyones && list_at(&s->holds, i).context != of) {
			i++;
			continue;
		}
		zend_long part = list_at(&s->holds, i).n;
		if (part > most - got) {
			part = most - got;
		}
		list_at(&s->holds, i).n -= part;
		got += part;
		if (list_at(&s->holds, i).n > 0) {
			i++;
			continue;
		}
		OWN_OBJ(gone);  // let go of once the list is in order
		obj_move(&gone, &list_at(&s->holds, i).context);
		list_take(&s->holds, i);
	}
	if (list_count(&s->holds) == 0) {
		unlist(s);
	}
	return got;
}

// The waits at the front get their permits while these are free, in the
// order they came. One that asks for more than is free holds back those
// behind it, so that it is not passed over for ever.
static void grant(semaphore *s)
{
	for (waiter *w; (w = s->first) != NULL && w->n <= s->free;) {
		note(s, w->context, w->n);
		s->free -= w->n;
		dequeue(s, w);
		w->granted = true;
		cairo_parked_wake(w->id);
	}
}

// n permits that are held go back: the releaser's own first, then those of
// the tasks it descends from (a task releases what its parent took for
// it), then anyone's, as Go lets one goroutine unlock what another locked.
static void give_back(semaphore *s, zend_long n)
{
	zend_object *own = cairo_fiber_own();
	zend_long left = n - taken(s, own, false, n);
	for (zend_object *up = own; left > 0 && up != NULL && (up = cairo_under_above(up)) != NULL;) {
		left -= taken(s, up, false, left);
	}
	if (left > 0) {
		taken(s, NULL, true, left);
	}
	s->free += n;
	grant(s);
}

void cairo_semaphore_task_ended(zend_object *context)
{
	for (semaphore *s = holding, *next; s != NULL; s = next) {
		next = s->next;  // s leaves the list with its last hold
		zend_long back = taken(s, context, false, ZEND_LONG_MAX);
		if (back == 0) {
			continue;
		}
		s->free += back;
		grant(s);
		char line[160];
		if (s->mutex) {
			snprintf(line, sizeof(line), "Cairo: a task ended with a %s locked, which was unlocked for it", ZSTR_VAL(s->std.ce->name));
		} else {
			snprintf(line, sizeof(line), "Cairo: a task ended with " ZEND_LONG_FMT " of the permits of a %s, which were released for it", back,
				ZSTR_VAL(s->std.ce->name));
		}
		php_log_err(line);
	}
}

// The wait where no fiber of a request waits (the thread's own stack, code
// outside every request), which PHP decides: sync.php has the scheduler run
// a task that takes the permits, or refuses. They are nobody's then.
static bool elsewhere(zval *this, zend_long n)
{
	zend_function *wait = zend_hash_str_find_ptr(EG(function_table), ZEND_STRL("cairo\\internal\\lockelsewhere"));
	if (wait == NULL) {
		zend_throw_error(NULL, "Cairo\\Internal\\lockElsewhere() is not declared");
		return false;
	}
	OWN_ARGS(args, 2);
	OWN_VAL(none);
	val_share(arg(args, 0), this);
	ZVAL_LONG(arg(args, 1), n);
	return own_call_known(wait, NULL, args, &none);
}

// The running fiber waits for n permits of s, which are *holder's then:
// false with an exception thrown, and nothing taken.
static bool wait_for(semaphore *s, zval *this, zend_long n, zend_object **holder)
{
	cairo_under u;
	int where = cairo_under_of(EG(active_fiber) != NULL ? cairo_fiber_current() : NULL, &u);
	if (where == CAIRO_UNDER_ENDED) {
		return false;
	}
	if (where == CAIRO_UNDER_ELSEWHERE) {
		*holder = NULL;
		return elsewhere(this, n);
	}
	OWN_OBJ(context);  // held for the length of the wait: the wait names it
	if (*holder != NULL) {
		obj_share(&context, *holder);
	}
	OWN_MEM(waiter, made);
	mem_new_zeroed(made, 1);
	waiter *w = mem_give(made);  // the fiber that waits lets go of it when it runs again
	w->id = cairo_under_wait_id();
	w->n = n;
	w->context = *holder;
	enqueue(s, w);
	// Until it has its permits or its context has ended: a fiber that other
	// code resumed has neither, and waits on.
	do {
		cairo_park_fiber(w->id, u.context, u.request, u.until, PARKED);
	} while (!w->granted && EG(exception) == NULL && !cairo_under_ended(&u));
	bool granted = w->granted;
	if (!granted) {
		dequeue(s, w);
	}
	mem_drop(w);
	if (granted && EG(exception) == NULL) {
		return true;
	}
	if (granted) {
		s->free += taken(s, *holder, false, n);  // PHP is destroying the fiber: nobody would release them
	}
	grant(s);  // those behind a wait that is over may fit now
	return false;
}

// Takes n permits of s for the task that runs, which waits for them where
// it must. False with an exception thrown. *holder is whose they are.
static bool acquire(semaphore *s, zval *this, zend_long n, zend_object **holder)
{
	*holder = cairo_fiber_own();
	if (EXPECTED(s->free >= n && s->first == NULL)) {
		note(s, *holder, n);
		s->free -= n;
		return true;
	}
	return wait_for(s, this, n, holder);
}

static bool try_acquire(semaphore *s, zend_long n)
{
	if (s->free < n || s->first != NULL) {
		return false;
	}
	note(s, cairo_fiber_own(), n);
	s->free -= n;
	return true;
}

// with(): $fn runs with n permits, which go back however it ended, by an
// exception or at the request's deadline, whose unwind passes every
// finally of PHP code but returns here. Only what the task still holds of
// them: the function may have released some itself, and a Cond's wait that
// its context ended holds none.
static void with(semaphore *s, zval *this, zend_long n, zend_fcall_info *fci, zend_fcall_info_cache *fcc, zval *return_value)
{
	zend_object *holder;
	if (!acquire(s, this, n, &holder)) {
		return;
	}
	OWN_OBJ(context);  // the call can end the task's binding (a fiber the app made, in Context::run())
	if (holder != NULL) {
		obj_share(&context, holder);
	}
	fci->retval = return_value;
	zend_call_function(fci, fcc);
	s->free += taken(s, holder, false, n);
	grant(s);
}

static bool in_range(const semaphore *s, zend_long n)
{
	if (n >= 1 && n <= s->permits) {
		return true;
	}
	zend_throw_exception_ex(spl_ce_InvalidArgumentException, 0, "permits must be between 1 and " ZEND_LONG_FMT, s->permits);
	return false;
}

// __construct(int $permits)
static ZEND_METHOD(Cairo_Internal_SemaphoreCore, __construct)
{
	zend_long permits;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(permits)
	ZEND_PARSE_PARAMETERS_END();
	semaphore *s = THIS_SEMAPHORE;
	if (permits < 1) {
		zend_throw_exception(spl_ce_InvalidArgumentException, "a semaphore has 1 permit or more", 0);
		return;
	}
	if (s->permits != 0) {
		zend_throw_exception(spl_ce_LogicException, "the semaphore has its permits already", 0);
		return;
	}
	s->permits = s->free = permits;
}

// acquire(int $permits = 1): void
static ZEND_METHOD(Cairo_Internal_SemaphoreCore, acquire)
{
	zend_long n = 1;
	ZEND_PARSE_PARAMETERS_START(0, 1)
		Z_PARAM_OPTIONAL
		Z_PARAM_LONG(n)
	ZEND_PARSE_PARAMETERS_END();
	semaphore *s = THIS_SEMAPHORE;
	zend_object *holder;
	if (in_range(s, n)) {
		acquire(s, ZEND_THIS, n, &holder);
	}
}

// tryAcquire(int $permits = 1): bool
static ZEND_METHOD(Cairo_Internal_SemaphoreCore, tryAcquire)
{
	zend_long n = 1;
	ZEND_PARSE_PARAMETERS_START(0, 1)
		Z_PARAM_OPTIONAL
		Z_PARAM_LONG(n)
	ZEND_PARSE_PARAMETERS_END();
	semaphore *s = THIS_SEMAPHORE;
	if (in_range(s, n)) {
		RETURN_BOOL(try_acquire(s, n));
	}
}

// release(int $permits = 1): void
static ZEND_METHOD(Cairo_Internal_SemaphoreCore, release)
{
	zend_long n = 1;
	ZEND_PARSE_PARAMETERS_START(0, 1)
		Z_PARAM_OPTIONAL
		Z_PARAM_LONG(n)
	ZEND_PARSE_PARAMETERS_END();
	semaphore *s = THIS_SEMAPHORE;
	if (!in_range(s, n)) {
		return;
	}
	if (n > s->permits - s->free) {
		zend_throw_exception(spl_ce_LogicException, "released more permits than are held", 0);
		return;
	}
	give_back(s, n);
}

// with(callable $fn, int $permits = 1): mixed
static ZEND_METHOD(Cairo_Internal_SemaphoreCore, with)
{
	zend_fcall_info fci;
	zend_fcall_info_cache fcc;
	zend_long n = 1;
	ZEND_PARSE_PARAMETERS_START(1, 2)
		Z_PARAM_FUNC(fci, fcc)
		Z_PARAM_OPTIONAL
		Z_PARAM_LONG(n)
	ZEND_PARSE_PARAMETERS_END();
	semaphore *s = THIS_SEMAPHORE;
	if (in_range(s, n)) {
		with(s, ZEND_THIS, n, &fci, &fcc, return_value);
	}
}

// available(): int
static ZEND_METHOD(Cairo_Internal_SemaphoreCore, available)
{
	ZEND_PARSE_PARAMETERS_NONE();
	RETURN_LONG(THIS_SEMAPHORE->free);
}

// disown(int $permits): void
// What the task that runs holds of them is nobody's from now on: for the
// task that took them for the thread's own stack (lockElsewhere()).
static ZEND_METHOD(Cairo_Internal_SemaphoreCore, disown)
{
	zend_long n;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(n)
	ZEND_PARSE_PARAMETERS_END();
	semaphore *s = THIS_SEMAPHORE;
	zend_object *own = cairo_fiber_own();
	if (own != NULL && n >= 1) {
		zend_long moved = taken(s, own, false, n);
		if (moved > 0) {
			note(s, NULL, moved);
		}
	}
}

// lock(): void
static ZEND_METHOD(Cairo_Internal_MutexCore, lock)
{
	ZEND_PARSE_PARAMETERS_NONE();
	zend_object *holder;
	acquire(THIS_SEMAPHORE, ZEND_THIS, 1, &holder);
}

// tryLock(): bool
static ZEND_METHOD(Cairo_Internal_MutexCore, tryLock)
{
	ZEND_PARSE_PARAMETERS_NONE();
	RETURN_BOOL(try_acquire(THIS_SEMAPHORE, 1));
}

// unlock(): void
static ZEND_METHOD(Cairo_Internal_MutexCore, unlock)
{
	ZEND_PARSE_PARAMETERS_NONE();
	semaphore *s = THIS_SEMAPHORE;
	if (s->free != 0) {
		zend_throw_exception(spl_ce_LogicException, "the mutex is not locked", 0);
		return;
	}
	give_back(s, 1);
}

// with(callable $fn): mixed
static ZEND_METHOD(Cairo_Internal_MutexCore, with)
{
	zend_fcall_info fci;
	zend_fcall_info_cache fcc;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_FUNC(fci, fcc)
	ZEND_PARSE_PARAMETERS_END();
	with(THIS_SEMAPHORE, ZEND_THIS, 1, &fci, &fcc, return_value);
}

static zend_object *semaphore_create(zend_class_entry *ce)
{
	semaphore *s = zend_object_alloc(sizeof(semaphore), ce);
	zend_object_std_init(&s->std, ce);
	object_properties_init(&s->std, ce);
	s->std.handlers = &handlers;
	s->mutex = instanceof_function(ce, mutex_class);
	s->permits = s->free = s->mutex ? 1 : 0;  // a semaphore's constructor says how many
	return &s->std;
}

static void semaphore_free(zend_object *obj)
{
	semaphore *s = semaphore_of(obj);
	zend_object_std_dtor(obj);
	unlist(s);
	while (list_count(&s->holds) > 0) {
		OWN_OBJ(gone);
		obj_move(&gone, &list_at(&s->holds, 0).context);
		list_take(&s->holds, 0);
	}
	list_drop(&s->holds);
	// A wait is its fiber's to free, and none is listed here but after a
	// fatal error, when no fiber runs again and PHP drops the request's
	// memory.
}

// What a semaphore holds, for PHP's cycle collector: the contexts of the
// tasks that hold its permits, which can lead back to it.
static HashTable *semaphore_gc(zend_object *obj, zval **table, int *n)
{
	semaphore *s = semaphore_of(obj);
	zend_get_gc_buffer *buffer = zend_get_gc_buffer_create();
	for (uint32_t i = 0, count = list_count(&s->holds); i < count; i++) {
		if (list_at(&s->holds, i).context != NULL) {
			zend_get_gc_buffer_add_obj(buffer, list_at(&s->holds, i).context);
		}
	}
	if (obj->properties == NULL) {  // else PHP reads the declared properties from that table
		for (int i = 0; i < obj->ce->default_properties_count; i++) {
			zend_get_gc_buffer_add_zval(buffer, OBJ_PROP_NUM(obj, i));
		}
	}
	zend_get_gc_buffer_use(buffer, table, n);
	return obj->properties;
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_construct, 0, 0, 1)
	ZEND_ARG_TYPE_INFO(0, permits, IS_LONG, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_permits, 0, 0, IS_VOID, 0)
	ZEND_ARG_TYPE_INFO_WITH_DEFAULT_VALUE(0, permits, IS_LONG, 0, "1")
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_try_permits, 0, 0, _IS_BOOL, 0)
	ZEND_ARG_TYPE_INFO_WITH_DEFAULT_VALUE(0, permits, IS_LONG, 0, "1")
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_with_permits, 0, 1, IS_MIXED, 0)
	ZEND_ARG_TYPE_INFO(0, fn, IS_CALLABLE, 0)
	ZEND_ARG_TYPE_INFO_WITH_DEFAULT_VALUE(0, permits, IS_LONG, 0, "1")
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_disown, 0, 1, IS_VOID, 0)
	ZEND_ARG_TYPE_INFO(0, permits, IS_LONG, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_with, 0, 1, IS_MIXED, 0)
	ZEND_ARG_TYPE_INFO(0, fn, IS_CALLABLE, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_void, 0, 0, IS_VOID, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_bool, 0, 0, _IS_BOOL, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_int, 0, 0, IS_LONG, 0)
ZEND_END_ARG_INFO()

#define SEMAPHORE_ME(name, arginfo) ZEND_ME(Cairo_Internal_SemaphoreCore, name, arginfo, ZEND_ACC_PUBLIC | ZEND_ACC_FINAL)
#define MUTEX_ME(name, arginfo) ZEND_ME(Cairo_Internal_MutexCore, name, arginfo, ZEND_ACC_PUBLIC | ZEND_ACC_FINAL)

static const zend_function_entry semaphore_methods[] = {
	ZEND_ME(Cairo_Internal_SemaphoreCore, __construct, arginfo_construct, ZEND_ACC_PUBLIC)
	SEMAPHORE_ME(acquire, arginfo_permits)
	SEMAPHORE_ME(tryAcquire, arginfo_try_permits)
	SEMAPHORE_ME(release, arginfo_permits)
	SEMAPHORE_ME(with, arginfo_with_permits)
	SEMAPHORE_ME(available, arginfo_int)
	SEMAPHORE_ME(disown, arginfo_disown)
	ZEND_FE_END
};

static const zend_function_entry mutex_methods[] = {
	MUTEX_ME(lock, arginfo_void)
	MUTEX_ME(tryLock, arginfo_bool)
	MUTEX_ME(unlock, arginfo_void)
	MUTEX_ME(with, arginfo_with)
	ZEND_MALIAS(Cairo_Internal_SemaphoreCore, disown, disown, arginfo_disown, ZEND_ACC_PUBLIC | ZEND_ACC_FINAL)
	ZEND_FE_END
};

// A class declared in PHP gets methods written in C only from a parent, as
// Cairo\Channel gets send() and recv() (channel.c).
static zend_class_entry *declare(const char *name, size_t len, const zend_function_entry *methods)
{
	zend_class_entry ce;
	INIT_CLASS_ENTRY_EX(ce, name, len, methods);
	zend_class_entry *registered = zend_register_internal_class(&ce);
	// A copy would share the fibers that wait on the first, and one that
	// was serialized would come back without what C keeps.
	registered->ce_flags |= ZEND_ACC_EXPLICIT_ABSTRACT_CLASS | ZEND_ACC_NOT_SERIALIZABLE;
	registered->create_object = semaphore_create;
	return registered;
}

void cairo_semaphore_startup(void)
{
	declare(ZEND_STRL("Cairo\\Internal\\SemaphoreCore"), semaphore_methods);
	mutex_class = declare(ZEND_STRL("Cairo\\Internal\\MutexCore"), mutex_methods);
	memcpy(&handlers, zend_get_std_object_handlers(), sizeof(handlers));
	handlers.offset = offsetof(semaphore, std);
	handlers.free_obj = semaphore_free;
	handlers.get_gc = semaphore_gc;
	handlers.clone_obj = NULL;
}
