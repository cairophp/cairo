// Cairo\Sync\Mutex and Cairo\Sync\Semaphore in C. See sync_semaphore.h.

#include <limits.h>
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
#include "_cgo_export.h"
#include "own.h"

#define PARKED 1  // Waits::PARKED: what the fiber waits in, for its request's probe

// What goLock is asked to do, and how many kinds of shared lock there are.
// Keep in sync with shared_lock.go.
enum { LOCK_TRY, LOCK_WANT, LOCK_LEAVE, LOCK_RELEASE, LOCK_RELEASE_UP_TO, LOCK_AVAILABLE, LOCK_NEW_HOLDER, LOCK_END_HOLDER };
enum { LOCK_KINDS = 3 };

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
	bool granted;         // of a shared lock's: never, it takes them itself (wait_shared())
	bool missed;          // of a shared lock's: it ran as the first, and others had taken the permits
} waiter;

typedef struct semaphore {
	zend_long permits, free;
	LIST(hold) holds;             // who holds the permits that are not free
	waiter *first, *last;         // the waits, the longest first
	struct semaphore *next, *prev;  // among those of the thread that something is held of
	// 1 + Go's number of the lock that the threads share by a name
	// (share()), and its kind there: 0 for the thread's own. The free
	// permits of such a lock are Go's (shared_lock.go), and what is here is
	// whose of this thread's tasks its permits are, and which of them wait.
	uint32_t shared;
	struct semaphore *next_waited, *prev_waited;  // among the thread's shared ones that a task waits for
	int kind;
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

// The thread's shared semaphores that a fiber waits for, which Go calls the
// thread for: each is on it while it has a wait.
REQUEST_PTR(semaphore *, waited);

static void enqueue(semaphore *s, waiter *w)
{
	if (s->shared != 0 && s->first == NULL) {
		s->prev_waited = NULL;
		s->next_waited = waited;
		if (waited != NULL) {
			waited->prev_waited = s;
		}
		waited = s;
	}
	w->next = NULL;
	w->prev = s->last;
	*(s->last != NULL ? &s->last->next : &s->first) = w;
	s->last = w;
}

static void dequeue(semaphore *s, waiter *w)
{
	*(w->prev != NULL ? &w->prev->next : &s->first) = w->next;
	*(w->next != NULL ? &w->next->prev : &s->last) = w->prev;
	if (s->shared != 0 && s->first == NULL) {
		*(s->prev_waited != NULL ? &s->prev_waited->next_waited : &waited) = s->next_waited;
		if (s->next_waited != NULL) {
			s->next_waited->prev_waited = s->prev_waited;
		}
	}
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

// This PHP request's number among those that hold permits of shared locks,
// by which Go releases what it still holds once it is over: 0 before its
// first shared lock.
static __thread uint64_t holder_id;

static uint64_t this_holder(void)
{
	if (holder_id == 0) {
		int64_t made = 0;
		goLock(cairo_thread_id(), LOCK_NEW_HOLDER, 0, 0, 0, 0, &made);
		holder_id = (uint64_t)made;
	}
	return holder_id;
}

void cairo_semaphore_request_end(void)
{
	if (holder_id != 0) {
		int64_t none = 0;
		goLock(cairo_thread_id(), LOCK_END_HOLDER, 0, 0, 0, holder_id, &none);
		holder_id = 0;
	}
}

// One step on the shared lock s in Go: what it answers, or -1 for a lock
// that is not there (share() takes the number that PHP code gives it).
static int64_t shared_step(const semaphore *s, int what, zend_long n)
{
	int64_t out = 0;
	return goLock(cairo_thread_id(), what, s->kind, (int)(s->shared - 1), n, this_holder(), &out) ? out : -1;
}

// How many permits the tasks of this thread hold.
static zend_long held_here(semaphore *s)
{
	zend_long held = 0;
	for (uint32_t i = 0, count = list_count(&s->holds); i < count; i++) {
		held += list_at(&s->holds, i).n;
	}
	return held;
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

// Wakes the fiber that waited longest for a shared lock, which asks Go for
// its permits when it runs (wait_shared()). They stay free until then: this
// thread goes on with the fiber that runs, which may want them again before
// it waits, and another thread may have use for them meanwhile.
static void wake_front(semaphore *s)
{
	if (s->first != NULL) {
		cairo_parked_wake(s->first->id);
	}
}

void cairo_semaphore_called(int64_t ref)
{
	for (semaphore *s = waited; s != NULL; s = s->next_waited) {
		if (s->kind == (int)(ref >> 32) && s->shared - 1 == (uint32_t)ref) {
			wake_front(s);
			return;
		}
	}
}

// n permits that nobody holds any more are free again. A shared lock's go
// back to Go, which calls the thread whose turn it is, and this thread's own
// next wait asks for them too, which needs no wake-up of a thread.
static void freed(semaphore *s, zend_long n)
{
	if (n <= 0) {
		return;
	}
	if (s->shared != 0) {
		shared_step(s, LOCK_RELEASE_UP_TO, n);
		wake_front(s);
		return;
	}
	s->free += n;
	grant(s);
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
	freed(s, n);
}

void cairo_semaphore_task_ended(zend_object *context)
{
	for (semaphore *s = holding, *next; s != NULL; s = next) {
		next = s->next;  // s leaves the list with its last hold
		zend_long back = taken(s, context, false, ZEND_LONG_MAX);
		if (back == 0) {
			continue;
		}
		freed(s, back);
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
typedef struct {
	semaphore *lock;
	zend_object *holder;  // the context that wait_for() holds a count of, or NULL
} lock_wait;

// What a wait for a lock waits for (deadlock.h).
static void waits_on(cairo_look *look, void *wait)
{
	const lock_wait *w = wait;
	cairo_deadlock_on(look, &w->lock->std);
	if (w->holder != NULL) {
		cairo_deadlock_holds_object(look, w->holder);
	}
	// A task that ends with permits has them released, and needs no
	// reference to the lock for it (cairo_semaphore_task_ended()).
	for (uint32_t i = 0, count = list_count(&w->lock->holds); i < count; i++) {
		if (list_at(&w->lock->holds, i).context != NULL) {
			cairo_deadlock_given_back(look, &w->lock->std, list_at(&w->lock->holds, i).context);
		}
	}
}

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
	lock_wait wait = {s, *holder};
	const cairo_waited on = {waits_on, &wait};
	// Until it has its permits or its context has ended: a fiber that other
	// code resumed has neither, and waits on.
	do {
		cairo_park_fiber(w->id, u.context, u.request, u.until, PARKED, &on);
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

// The wait for n permits of a shared lock where no fiber of a request waits:
// a Go operation that sync.php makes, which has a place of its own in Go's
// line.
static bool shared_elsewhere(semaphore *s, zend_long n)
{
	zend_function *wait = zend_hash_str_find_ptr(EG(function_table), ZEND_STRL("cairo\\internal\\sharedlock"));
	if (wait == NULL) {
		zend_throw_error(NULL, "Cairo\\Internal\\sharedLock() is not declared");
		return false;
	}
	OWN_ARGS(args, 4);
	OWN_VAL(none);
	ZVAL_LONG(arg(args, 0), s->kind);
	ZVAL_LONG(arg(args, 1), (zend_long)s->shared - 1);
	ZVAL_LONG(arg(args, 2), n);
	ZVAL_LONG(arg(args, 3), (zend_long)this_holder());
	return own_call_known(wait, NULL, args, &none);
}

// The wait of a fiber for n permits of a shared lock. The first of the
// thread's waits asks Go, which keeps one place for the thread and calls it
// when there may be some; those behind it wait for it to leave. Another
// thread can release them, so nobody looks whether the wait can end
// (deadlock.h).
static bool wait_shared(semaphore *s, zend_long n, zend_object *holder)
{
	cairo_under u;
	int where = cairo_under_of(EG(active_fiber) != NULL ? cairo_fiber_current() : NULL, &u);
	if (where == CAIRO_UNDER_ENDED) {
		return false;
	}
	OWN_OBJ(context);  // held for the length of the wait: the note after it names it
	if (holder != NULL) {
		obj_share(&context, holder);
	}
	if (where == CAIRO_UNDER_ELSEWHERE) {
		if (!shared_elsewhere(s, n)) {
			return false;
		}
		note(s, holder, n);
		return true;
	}
	OWN_MEM(waiter, made);
	mem_new_zeroed(made, 1);
	waiter *w = mem_give(made);  // the fiber that waits lets go of it when it runs again
	w->id = cairo_under_wait_id();
	enqueue(s, w);
	bool took = false;
	for (;;) {
		if (s->first == w && (took = shared_step(s, LOCK_WANT, n) == 1)) {
			break;
		}
		cairo_park_fiber(w->id, u.context, u.request, u.until, PARKED, NULL);
		if (EG(exception) != NULL || cairo_under_ended(&u)) {
			break;
		}
		w->missed = s->first == w;  // unless it has them now
	}
	if (took) {
		note(s, holder, n);
	}
	bool first = s->first == w;
	dequeue(s, w);
	mem_drop(w);
	if (s->first == NULL) {
		if (!took) {
			shared_step(s, LOCK_LEAVE, 0);
		}
	} else if (first && held_here(s) < s->permits) {
		wake_front(s);  // the next asks for itself; where this thread has them all, their release wakes it
	}
	return took;
}

// Whether a task that has not waited may ask for permits of a shared lock:
// not past one of this thread that ran and found them taken again. One that
// was only woken has lost nothing yet: it runs when this fiber waits.
static bool may_pass(const semaphore *s)
{
	return s->first == NULL || !s->first->missed;
}

// Takes n permits of a lock that the threads share, for the task whose
// context is holder. Go has the permits, and the wait for them is the
// fiber's, as for the thread's own lock. A fatal error before they are noted
// here ends the PHP request, and Go releases what a request that is over
// still holds.
static bool acquire_shared(semaphore *s, zend_long n, zend_object *holder)
{
	int64_t took = may_pass(s) ? shared_step(s, LOCK_TRY, n) : 0;
	if (took < 0) {
		zend_throw_error(NULL, "no such shared lock");
		return false;
	}
	if (took == 0) {
		return wait_shared(s, n, holder);
	}
	note(s, holder, n);
	return true;
}

// Takes n permits of s for the task that runs, which waits for them where
// it must. False with an exception thrown. *holder is whose they are.
static bool acquire(semaphore *s, zval *this, zend_long n, zend_object **holder)
{
	*holder = cairo_fiber_own();
	if (UNEXPECTED(s->shared != 0)) {
		return acquire_shared(s, n, *holder);
	}
	if (EXPECTED(s->free >= n && s->first == NULL)) {
		note(s, *holder, n);
		s->free -= n;
		return true;
	}
	return wait_for(s, this, n, holder);
}

static bool try_acquire(semaphore *s, zend_long n)
{
	if (s->shared != 0) {
		int64_t took = may_pass(s) ? shared_step(s, LOCK_TRY, n) : 0;
		if (took < 0) {
			zend_throw_error(NULL, "no such shared lock");
		} else if (took == 1) {
			note(s, cairo_fiber_own(), n);
		}
		return took == 1;
	}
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
	freed(s, taken(s, holder, false, n));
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
	if (n > (s->shared != 0 ? held_here(s) : s->permits - s->free)) {
		zend_throw_exception(spl_ce_LogicException,
			s->shared != 0 ? "released more permits than this thread holds of the shared semaphore" : "released more permits than are held", 0);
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
	semaphore *s = THIS_SEMAPHORE;
	if (s->shared != 0) {
		int64_t free = shared_step(s, LOCK_AVAILABLE, 0);
		RETURN_LONG(free < 0 ? 0 : free);
	}
	RETURN_LONG(s->free);
}

// share(int $kind, int $id): void
// Makes a lock that nothing was taken of the one that the threads share as
// Go's lock $id of $kind (sync.php: Mutex::named(), Semaphore::named(), the
// lock of a Once::named()). A number that Go does not have is refused at
// the first step.
static ZEND_METHOD(Cairo_Internal_SemaphoreCore, share)
{
	zend_long kind, id;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_LONG(kind)
		Z_PARAM_LONG(id)
	ZEND_PARSE_PARAMETERS_END();
	semaphore *s = THIS_SEMAPHORE;
	if (s->shared != 0 || s->permits == 0 || s->free != s->permits || s->first != NULL) {
		zend_throw_exception(spl_ce_LogicException, "only a lock that nothing was taken of can be shared", 0);
		return;
	}
	if (kind < 0 || kind >= LOCK_KINDS || id < 0 || id >= INT_MAX) {
		zend_throw_exception(spl_ce_InvalidArgumentException, "no such shared lock", 0);
		return;
	}
	s->kind = (int)kind;
	s->shared = (uint32_t)id + 1;
}

// isShared(): bool
static ZEND_METHOD(Cairo_Internal_SemaphoreCore, isShared)
{
	ZEND_PARSE_PARAMETERS_NONE();
	RETURN_BOOL(THIS_SEMAPHORE->shared != 0);
}

// cairo_locks_job_ended(): void. An offload thread's job is over: what it
// took and did not release goes back, as a task's does. A job runs on the
// thread's own stack, so its permits are nobody's.
PHP_FUNCTION(cairo_locks_job_ended)
{
	ZEND_PARSE_PARAMETERS_NONE();
	cairo_semaphore_task_ended(NULL);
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
	if (s->shared != 0 ? held_here(s) == 0 : s->free != 0) {
		zend_throw_exception(spl_ce_LogicException, s->shared != 0 ? "this thread has not locked the shared mutex" : "the mutex is not locked", 0);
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
	if (s->shared != 0) {
		freed(s, held_here(s));  // nothing of this thread could release them any more
	}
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

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_share, 0, 2, IS_VOID, 0)
	ZEND_ARG_TYPE_INFO(0, kind, IS_LONG, 0)
	ZEND_ARG_TYPE_INFO(0, id, IS_LONG, 0)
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
	SEMAPHORE_ME(share, arginfo_share)
	SEMAPHORE_ME(isShared, arginfo_bool)
	ZEND_FE_END
};

static const zend_function_entry mutex_methods[] = {
	MUTEX_ME(lock, arginfo_void)
	MUTEX_ME(tryLock, arginfo_bool)
	MUTEX_ME(unlock, arginfo_void)
	MUTEX_ME(with, arginfo_with)
	ZEND_MALIAS(Cairo_Internal_SemaphoreCore, disown, disown, arginfo_disown, ZEND_ACC_PUBLIC | ZEND_ACC_FINAL)
	ZEND_MALIAS(Cairo_Internal_SemaphoreCore, share, share, arginfo_share, ZEND_ACC_PUBLIC | ZEND_ACC_FINAL)
	ZEND_MALIAS(Cairo_Internal_SemaphoreCore, isShared, isShared, arginfo_bool, ZEND_ACC_PUBLIC | ZEND_ACC_FINAL)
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
