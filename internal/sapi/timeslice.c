// App::timeSlice(): the fiber that has computed for a whole slice gives way
// to the thread's other fibers. A thread of its own finds it and interrupts
// its PHP thread (the watcher, below); then comes the interrupt, in whatever
// fiber is running.

#include <pthread.h>
#include <signal.h>
#include <stdatomic.h>
#include <time.h>

#include <php.h>

#include "timeslice.h"

// By thread id: ASKED by the watcher, taken by the thread, or left for the
// watcher to ask again: REFUSED where the fiber cannot give way for a
// while, SOON where it can a few opcodes on.
enum { NOT_ASKED, ASKED, REFUSED, SOON };

static atomic_int slice_over[CAIRO_MAX_THREADS];
static int64_t slice_ns;

// By thread id: the CPU clock of a request thread, which it names as its
// scheduler starts and takes back when it ends. 0: none, which is no
// thread's CPU clock.
static _Atomic clockid_t cpu_clock[CAIRO_MAX_THREADS];
static atomic_int named;   // one more than the highest id that named one

static int64_t clock_ns(clockid_t clock)
{
	struct timespec ts;
	if (clock_gettime(clock, &ts) != 0) {
		return -1;
	}
	return (int64_t)ts.tv_sec * 1000000000 + ts.tv_nsec;
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_timeslice_thread, 0, 0, 0)
ZEND_END_ARG_INFO()

// cairo_timeslice_thread(): void
// On a request thread whose scheduler starts: the watcher reads its CPU
// clock from now on.
PHP_FUNCTION(cairo_timeslice_thread)
{
	ZEND_PARSE_PARAMETERS_NONE();
	int tid = cairo_thread_id();
	clockid_t clock;
	if (tid < 0 || tid >= CAIRO_MAX_THREADS || pthread_getcpuclockid(pthread_self(), &clock) != 0) {
		return;
	}
	atomic_store(&cpu_clock[tid], clock);
	for (int n = atomic_load(&named); n <= tid && !atomic_compare_exchange_weak(&named, &n, tid + 1);) {
	}
}

// The thread ends: its id is another thread's next.
static void cairo_timeslice_thread_end(void)
{
	int tid = cairo_thread_id();
	clockid_t clock;
	if (tid >= 0 && tid < CAIRO_MAX_THREADS && pthread_getcpuclockid(pthread_self(), &clock) == 0) {
		atomic_compare_exchange_strong(&cpu_clock[tid], &clock, 0);
	}
}

// The watcher. A thread and not a goroutine: a timer of Go's that fires
// every few milliseconds keeps Go's own monitor thread awake (it wakes for
// the timer and again for each call into C, and polls every 20 µs for a
// while each time). With two PHP threads at work on one CPU that was 7
// thread switches for each look and 2.4% of the CPU, which a Laravel page
// paid as 2 to 6% more CPU for each request. Here a look is one wake-up of
// one thread.

enum {
	RETRY = 1000000,     // how soon a fiber that could not give way is asked again, at first
	SOONEST = 1000000,   // and no two looks are closer than this
	IDLE = 4,            // looks while no thread runs PHP are this many slices apart
};

// What the watcher knows of a thread from its last look.
typedef struct {
	clockid_t clock;   // whose numbers these are: a thread's id is used again
	int64_t since;     // when the fiber that ran then began
	int64_t had;       // the CPU time that fiber had had, at most
	int64_t cpu;       // the thread's CPU clock
	int64_t at;        // when that look was
} watched;

static watched seen[CAIRO_MAX_THREADS];   // the watcher's own
static pthread_t watcher;
static pthread_mutex_t watch_lock = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t watch_end;          // on CLOCK_MONOTONIC: watch_init()
static pthread_once_t watch_once = PTHREAD_ONCE_INIT;
static bool watching, watch_ended;        // under watch_lock

static int64_t least(int64_t a, int64_t b)
{
	return a < b ? a : b;
}

// The CPU time, at most, that the fiber which a thread runs since `since`
// has had at now, where cpu is the thread's CPU clock. A slice is CPU time
// and not time on the clock: a thread that the system keeps off its CPU
// (more threads than CPUs, a container at its limit) or that a call holds
// has not computed, and counted by the clock its fibers were asked to give
// way for nothing, 230 times a second in the measurement above. The fiber
// cannot have had more than its thread computed between the looks that saw
// it, nor more than the time that passed. A thread that is seen for the
// first time is counted by the clock.
static int64_t cpu_had(watched *w, clockid_t clock, int64_t since, int64_t now, int64_t cpu)
{
	int64_t had = now - since;
	if (w->clock == clock) {
		int64_t ran = cpu - w->cpu;
		if (w->since == since) {
			ran = w->had + least(ran, now - w->at);
		}
		had = least(had, ran);
	}
	*w = (watched){.clock = clock, .since = since, .had = had, .cpu = cpu, .at = now};
	return had;
}

// One look at the request threads: asks the fibers that have had their
// slice to give way, and returns in how many nanoseconds the next slice can
// end. *retry is how soon a fiber that cannot give way where it is gets
// asked again: twice as long each time it still cannot, up to a slice.
static int64_t look(int64_t *retry)
{
	int64_t now = clock_ns(CLOCK_REALTIME);   // the clock of cairo_thread_runs_since()
	int64_t next = IDLE * slice_ns;
	bool cannot = false, soon = false;
	for (int tid = 0, n = atomic_load(&named); tid < n; tid++) {
		clockid_t clock = atomic_load(&cpu_clock[tid]);
		int64_t since = clock != 0 ? cairo_thread_runs_since(tid) : 0;
		int64_t cpu = since != 0 ? clock_ns(clock) : -1;
		if (cpu < 0) {
			continue;   // in its loop, or a thread that has ended
		}
		int64_t left = slice_ns - cpu_had(&seen[tid], clock, since, now, cpu);
		if (left > 0) {
			next = least(next, left);
			continue;
		}
		// What became of the slice that the fiber was asked to end last,
		// if it still runs: where it was, it did not give way.
		int state = atomic_exchange(&slice_over[tid], ASKED);
		cannot = cannot || state == REFUSED;
		soon = soon || state == SOON;
		cairo_vm_interrupt(tid);
		next = least(next, slice_ns);
	}
	if (soon) {
		next = least(next, RETRY);   // it can a few opcodes on
	} else if (cannot) {
		next = least(next, *retry);
		*retry = least(2 * *retry, slice_ns);
	} else {
		*retry = RETRY;
	}
	return next > SOONEST ? next : SOONEST;
}

static void *watch(void *arg)
{
	(void)arg;
	// A signal for the process is Go's to take, on a thread of Go's.
	sigset_t all;
	sigfillset(&all);
	pthread_sigmask(SIG_BLOCK, &all, NULL);

	int64_t wait = slice_ns, retry = RETRY;
	pthread_mutex_lock(&watch_lock);
	while (!watch_ended) {
		struct timespec until;
		clock_gettime(CLOCK_MONOTONIC, &until);
		until.tv_sec += (until.tv_nsec + wait) / 1000000000;
		until.tv_nsec = (until.tv_nsec + wait) % 1000000000;
		int woken = 0;   // by the end of the watch, or for nothing
		while (!watch_ended && woken == 0) {
			woken = pthread_cond_timedwait(&watch_end, &watch_lock, &until);
		}
		if (!watch_ended) {
			wait = look(&retry);
		}
	}
	pthread_mutex_unlock(&watch_lock);
	return NULL;
}

static void watch_init(void)
{
	pthread_condattr_t attr;
	pthread_condattr_init(&attr);
	pthread_condattr_setclock(&attr, CLOCK_MONOTONIC);
	pthread_cond_init(&watch_end, &attr);
	pthread_condattr_destroy(&attr);
}

int cairo_timeslice_start(int64_t ns)
{
	pthread_once(&watch_once, watch_init);
	pthread_mutex_lock(&watch_lock);
	int rc = 0;
	if (!watching) {
		slice_ns = ns;
		watch_ended = false;
		rc = pthread_create(&watcher, NULL, watch, NULL);
		watching = rc == 0;
	}
	pthread_mutex_unlock(&watch_lock);
	return rc == 0 ? 0 : -1;
}

void cairo_timeslice_stop(void)
{
	pthread_mutex_lock(&watch_lock);
	bool was = watching;
	watching = false;
	watch_ended = true;
	pthread_cond_signal(&watch_end);
	pthread_mutex_unlock(&watch_lock);
	if (was) {
		pthread_join(watcher, NULL);
	}
}

// Cairo\Internal\endSlice() parks the fiber unless the code that runs is
// Cairo's own: whether it did.
static bool give_way(zend_string *file)
{
	zval fn, ret, args[2];
	ZVAL_STRING(&fn, "Cairo\\Internal\\endSlice");
	if (file != NULL) {
		ZVAL_STR_COPY(&args[0], file);
	} else {
		ZVAL_NULL(&args[0]);
	}
	ZVAL_DOUBLE(&args[1], (double)slice_ns / 1e9);
	ZVAL_UNDEF(&ret);
	call_user_function(NULL, NULL, &fn, &ret, 2, args);
	bool gave = Z_TYPE(ret) == IS_TRUE;
	zval_ptr_dtor(&fn);
	zval_ptr_dtor(&args[0]);
	zval_ptr_dtor(&ret);
	return gave;
}

// What the thread says of a slice it did not end.
static void leave(int tid, int state)
{
	int asked = NOT_ASKED;   // unless the watcher has asked again meanwhile
	atomic_compare_exchange_strong(&slice_over[tid], &asked, state);
}

// The thread's interrupt. The fiber that had its slice may have waited or
// ended since the watcher looked: the one that runs in its place has had no slice
// yet and is left alone.
static void cairo_timeslice_interrupt(int tid)
{
	int asked = ASKED;
	if (!atomic_compare_exchange_strong(&slice_over[tid], &asked, NOT_ASKED) || cairo_fiber_ran() < slice_ns / 2) {
		return;
	}
	zend_string *file;
	switch (cairo_fiber_may_give_way(&file)) {
	case CAIRO_GIVES_WAY:
		if (!give_way(file)) {
			leave(tid, REFUSED);
		}
		break;
	case CAIRO_GIVES_WAY_AFTER_CALL:
		// PHP goes on with the opcode of the call, and takes an interrupt
		// that is asked for here at its next place for one.
		leave(tid, ASKED);
		zend_atomic_bool_store_ex(&EG(vm_interrupt), true);
		break;
	case CAIRO_GIVES_WAY_SOON:
		// Asked for here, PHP could take it again before the opcode that is
		// next has run, and again: the watcher asks.
		leave(tid, SOON);
		break;
	default:
		leave(tid, REFUSED);
	}
}

static const zend_function_entry timeslice_functions[] = {
	PHP_FE(cairo_timeslice_thread, arginfo_cairo_timeslice_thread)
	PHP_FE_END
};

const cairo_extension cairo_timeslice = {
	.request_end = cairo_timeslice_thread_end,
	.interrupt = cairo_timeslice_interrupt,
	.functions = timeslice_functions,
};
