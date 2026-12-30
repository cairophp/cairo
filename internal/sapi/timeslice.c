// App::timeSlice(): the fiber that has computed for a whole slice gives way
// to the thread's other fibers. A thread of its own finds it and interrupts
// its PHP thread (the watcher, below); then comes the interrupt, in whatever
// fiber is running.

#include <pthread.h>
#include <semaphore.h>
#include <signal.h>
#include <stdatomic.h>
#include <sys/syscall.h>
#include <time.h>
#include <unistd.h>

#include <php.h>
#include <zend_fibers.h>

#include "last_errors.h"
#include "own_handlers.h"
#include "sched_batch.h"
#include "timeslice.h"
#include "own.h"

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

// The timer of a request thread. The watcher does not look at the threads
// every slice: it sleeps until a thread has computed for a whole slice with
// no fiber of its loop begun in the second half of it, which a timer on the
// thread's CPU clock tells it, with a signal that only the watcher's thread
// gets and that it waits for (nothing is interrupted, and no handler runs).
// The thread sets the timer again as its loop switches to a fiber, when it
// last did more than half a slice ago: at most two system calls a slice,
// and a server whose requests each compute for less than half a slice
// never wakes the watcher. With the watcher looking once a slice instead,
// each look woke a thread on a CPU that the PHP threads wait for where they
// outnumber the CPUs: 1.3 to 1.6% more CPU for a Laravel and a Symfony page
// with 4 PHP threads on 2 cores and slices of 5 ms, with no fiber asked.
// The timer counts CPU time, so a thread that sleeps sets nothing off.
#ifndef sigev_notify_thread_id
#define sigev_notify_thread_id _sigev_un._tid
#endif

#define SLICE_SIGNAL (SIGRTMIN + 7)

static _Atomic pid_t watcher_tid;                    // the watcher's thread, for the timers; 0 while there is none
static _Atomic int64_t armed_at[CAIRO_MAX_THREADS];   // by thread id: when the fiber began that its timer was last set for
static atomic_bool untimed[CAIRO_MAX_THREADS];        // by thread id: it got no timer, and the watcher looks at it every slice
static atomic_int untimed_n;

// A fiber that had a whole slice, gave way and goes on has shown that it
// computes: its slices from then on, until it waits, are a quarter of a
// slice (again_ns, and no less than the watcher's closest looks). With every
// slice the same, three requests that computed on two threads had half of
// each thread between them, and the page that waits beside them was
// answered a quarter as often as with these.
//
// A timer on a CPU clock ends at a tick of the kernel's, up to one tick
// late (1 ms, or 4 on many servers' kernels). So it is set a tick short
// where that still leaves most of a slice (long_ns), and the watcher waits
// for the rest by the clock. Where a tick is more than a quarter of the
// slice it is set to the whole slice, and the first slice of a request can
// be up to a tick longer: set shorter, the timer would end for every
// request that computes for a millisecond. No timer tells of a shorter
// slice, which can be less than a tick: the watcher goes on looking at a
// thread while a fiber that it made give way waits to go on or has gone on
// (behind, cairo_thread_went_on()), and that fiber's timer is a backstop.
static int64_t again_ns, long_ns;   // set before the watcher's thread starts
static atomic_int behind[CAIRO_MAX_THREADS];   // by thread id: its fibers that gave way and have not gone on

enum { AGAIN = 4 };

static void timer_lengths(void)
{
	struct timespec res;
	int64_t tick = clock_getres(CLOCK_MONOTONIC_COARSE, &res) == 0 ? (int64_t)res.tv_sec * 1000000000 + res.tv_nsec : 4000000;
	again_ns = slice_ns / AGAIN > 1000000 ? slice_ns / AGAIN : 1000000;   // SOONEST, below
	again_ns = again_ns < slice_ns ? again_ns : slice_ns;
	long_ns = 4 * tick <= slice_ns ? slice_ns - tick : slice_ns;
}

// The slice of the fiber that thread tid runs.
static int64_t slice_of(int tid)
{
	return cairo_thread_went_on(tid) ? again_ns : slice_ns;
}

static __thread timer_t slice_timer;
static __thread pid_t timer_for;                  // the watcher's thread that the timer signals
static __thread zend_fiber_context *gave_way;   // the fiber that last gave way, until the loop resumes it
static __thread enum { NO_TIMER, TIMER, NO_TIMER_TO_HAVE } timer_state;

// On a request thread: makes its timer, which signals the watcher with the
// thread's id.
static void timer_make(int tid)
{
	clockid_t clock = atomic_load(&cpu_clock[tid]);
	struct sigevent ev;
	memset(&ev, 0, sizeof(ev));
	ev.sigev_notify = SIGEV_THREAD_ID;
	ev.sigev_signo = SLICE_SIGNAL;
	timer_for = atomic_load(&watcher_tid);
	ev.sigev_notify_thread_id = timer_for;
	ev.sigev_value.sival_int = tid;
	atomic_store(&armed_at[tid], 0);
	if (clock != 0 && timer_create(clock, &ev, &slice_timer) == 0) {
		timer_state = TIMER;
		return;
	}
	timer_state = NO_TIMER_TO_HAVE;
	if (!atomic_exchange(&untimed[tid], true)) {
		atomic_fetch_add(&untimed_n, 1);
	}
}

static void timer_end(int tid)
{
	gave_way = NULL;
	if (timer_state == TIMER) {
		timer_delete(slice_timer);
	}
	timer_state = NO_TIMER;
	if (atomic_exchange(&untimed[tid], false)) {
		atomic_fetch_sub(&untimed_n, 1);
	}
}

// The thread's loop goes on to a fiber (the extension's turn, which also
// tells of a fiber that hands the thread straight to the next one): the
// timer is set to a slice of CPU time from now, unless it was set for a
// fiber that began less than half a slice before this one: that timer ends
// when this fiber has had more than half its slice, and the watcher waits
// for the rest by the clock.
static void timeslice_turn(zend_fiber_context *to)
{
	pid_t watcher_now = atomic_load_explicit(&watcher_tid, memory_order_relaxed);
	if (watcher_now == 0 && timer_state != TIMER) {
		return;
	}
	int tid = cairo_thread_id();
	if (tid < 0 || tid >= CAIRO_MAX_THREADS || atomic_load_explicit(&cpu_clock[tid], memory_order_relaxed) == 0) {
		return;
	}
	if (watcher_now == 0) {
		timer_end(tid); // the watcher has stopped: the timer would signal a thread that is gone
		return;
	}
	if (timer_state != NO_TIMER && timer_for != watcher_now) {
		// A watcher that started after this one's timer was made: the
		// timer would signal a thread that is gone.
		timer_end(tid);
	}
	if (timer_state != TIMER) {
		if (timer_state == NO_TIMER_TO_HAVE) {
			return;
		}
		timer_make(tid);
		if (timer_state != TIMER) {
			return;
		}
	}
	bool goes_on = to == gave_way;
	gave_way = goes_on ? NULL : gave_way;
	int64_t began = cairo_thread_runs_since(tid);
	if (!goes_on && began - atomic_load_explicit(&armed_at[tid], memory_order_relaxed) <= long_ns / 2) {
		return;
	}
	struct itimerspec in = {.it_value = {.tv_sec = long_ns / 1000000000, .tv_nsec = long_ns % 1000000000}};
	// A fiber that goes on began long ago: the next fiber sets the timer
	// again.
	atomic_store(&armed_at[tid], goes_on ? began - long_ns : began);
	timer_settime(slice_timer, 0, &in, NULL);
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_timeslice_thread, 0, 0, 0)
ZEND_END_ARG_INFO()

// cairo_timeslice_thread(): void
// On a request thread whose scheduler starts, and on a program's thread
// whose slices are others now: the watcher reads its CPU clock from now on.
// The thread gets its timer at its first fiber, or here where a fiber runs:
// a task that it starts runs in the same turn, and one that computed right
// after Config::timeSlice() had the thread until it ended.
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
	timeslice_turn(EG(current_fiber_context));
}

// The thread ends: its id is another thread's next.
static void cairo_timeslice_thread_end(void)
{
	int tid = cairo_thread_id();
	clockid_t clock;
	if (tid >= 0 && tid < CAIRO_MAX_THREADS && pthread_getcpuclockid(pthread_self(), &clock) == 0) {
		timer_end(tid);
		atomic_compare_exchange_strong(&cpu_clock[tid], &clock, 0);
	}
}

// The watcher. A thread and not a goroutine: a timer of Go's that fires
// every few milliseconds keeps Go's own monitor thread awake (it wakes for
// the timer and again for each call into C, and polls every 20 µs for a
// while each time). With two PHP threads at work on one CPU that was 7
// thread switches for each look and 2.4% of the CPU, which a Laravel page
// paid as 2 to 6% more CPU for each request. Here a look is one wake-up of
// one thread, and it looks only at the threads whose timers told it to
// (hot), until each has set its timer again.

enum {
	RETRY = 1000000,     // how soon a fiber that could not give way is asked again, at first
	SOONEST = 1000000,   // and no two looks are closer than this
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
static bool hot[CAIRO_MAX_THREADS];       // the watcher's own: the thread's timer ended, and it has not set it again
static int64_t fired[CAIRO_MAX_THREADS];  // the watcher's own: the armed_at of the timer that ended
static int nhot;
static pthread_t watcher;
static pthread_mutex_t watch_lock = PTHREAD_MUTEX_INITIALIZER;
static bool watching;                     // under watch_lock
static atomic_bool watch_ended;
static sem_t watcher_named;               // the watcher has its signals blocked and its thread's id told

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

// The watcher need not look at thread tid any more: it runs no PHP, or it
// has set its timer again, which covers the fiber that runs.
static bool cooled(int tid, int64_t since)
{
	if (atomic_load(&untimed[tid])) {
		return false;
	}
	if (!hot[tid]) {
		return true;
	}
	if (atomic_load(&behind[tid]) > 0 || cairo_thread_went_on(tid)) {
		return false;   // its slices are shorter than a timer tells
	}
	if (since == 0 || atomic_load(&armed_at[tid]) != fired[tid]) {
		hot[tid] = false;
		nhot--;
		return true;
	}
	return false;
}

// One look at the request threads whose timers ended: asks the fibers that
// have had their slice to give way, and returns in how many nanoseconds the
// next slice can end, or -1 when no thread is left to look at. *retry is
// how soon a fiber that cannot give way where it is gets asked again: twice
// as long each time it still cannot, up to a slice.
static int64_t look(int64_t *retry)
{
	if (nhot == 0 && atomic_load(&untimed_n) == 0) {
		*retry = RETRY;
		return -1;
	}
	int64_t now = clock_ns(CLOCK_MONOTONIC);   // the clock of cairo_thread_runs_since()
	int64_t next = -1;
	bool cannot = false, soon = false;
	for (int tid = 0, n = atomic_load(&named); tid < n; tid++) {
		if (!hot[tid] && !atomic_load_explicit(&untimed[tid], memory_order_relaxed)) {
			continue;
		}
		clockid_t clock = atomic_load(&cpu_clock[tid]);
		int64_t since = clock != 0 ? cairo_thread_runs_since(tid) : 0;
		if (cooled(tid, since)) {
			continue;
		}
		int64_t cpu = since != 0 ? clock_ns(clock) : -1;
		if (cpu < 0) {
			// In its loop: a thread with no timer, or one whose fiber
			// that gave way goes on soon.
			int64_t soonest = atomic_load(&behind[tid]) > 0 ? again_ns : slice_ns;
			next = next < 0 ? soonest : least(next, soonest);
			continue;
		}
		int64_t left = slice_of(tid) - cpu_had(&seen[tid], clock, since, now, cpu);
		if (left > 0) {
			// Another fiber of the thread may go on before this one's
			// slice is over.
			left = atomic_load(&behind[tid]) > 0 ? least(left, again_ns) : left;
			next = next < 0 ? left : least(next, left);
			continue;
		}
		// What became of the slice that the fiber was asked to end last,
		// if it still runs: where it was, it did not give way.
		int state = atomic_exchange(&slice_over[tid], ASKED);
		cannot = cannot || state == REFUSED;
		soon = soon || state == SOON;
		cairo_vm_interrupt(tid);
		next = next < 0 ? again_ns : least(next, again_ns);   // it goes on with a shorter slice
	}
	if (next < 0) {
		*retry = RETRY;
		return -1;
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

// A timer ended: the watcher looks at its thread from now on.
static void heat(const siginfo_t *info)
{
	int tid = info->si_value.sival_int;
	if (info->si_code != SI_TIMER || tid < 0 || tid >= CAIRO_MAX_THREADS) {
		return;   // the end of the watch
	}
	fired[tid] = atomic_load(&armed_at[tid]);
	if (!hot[tid]) {
		hot[tid] = true;
		nhot++;
	}
}

static void *watch(void *arg)
{
	(void)arg;
	// A signal for the process is Go's to take, on a thread of Go's. The
	// timers' signal is this thread's alone and stays blocked: it is waited
	// for, and no handler runs.
	sigset_t all, timers;
	sigfillset(&all);
	pthread_sigmask(SIG_BLOCK, &all, NULL);
	sigemptyset(&timers);
	sigaddset(&timers, SLICE_SIGNAL);
	// Where the server's threads are batch (sched_batch.go), this one is
	// not: its wake is the one that has to come while every CPU runs PHP.
	cairo_sched_normal_self();
	atomic_store(&watcher_tid, (pid_t)syscall(SYS_gettid));
	sem_post(&watcher_named);

	int64_t wait = -1, retry = RETRY;
	while (!atomic_load(&watch_ended)) {
		struct timespec for_ns = {.tv_sec = wait / 1000000000, .tv_nsec = wait % 1000000000};
		struct timespec none = {0, 0};
		siginfo_t info;
		// Until a timer ends, or for as long as the last look said.
		if (sigtimedwait(&timers, &info, wait < 0 ? NULL : &for_ns) > 0) {
			do {
				heat(&info);
			} while (sigtimedwait(&timers, &info, &none) > 0);
		}
		if (!atomic_load(&watch_ended)) {
			wait = look(&retry);
		}
	}
	atomic_store(&watcher_tid, 0);
	return NULL;
}

int cairo_timeslice_start(int64_t ns)
{
	pthread_mutex_lock(&watch_lock);
	int rc = 0;
	if (!watching) {
		slice_ns = ns;
		timer_lengths();
		atomic_store(&watch_ended, false);
		// The start waits until the watcher has told its thread's id: a
		// fiber that begins before that gets no timer (its thread has
		// nobody to signal), and one that computes from then on had its
		// thread until it ended, a whole second in a test that asked a
		// server right as it started.
		rc = sem_init(&watcher_named, 0, 0);
		rc = rc == 0 ? pthread_create(&watcher, NULL, watch, NULL) : rc;
		watching = rc == 0;
		while (watching && sem_wait(&watcher_named) != 0) {
		}
	}
	pthread_mutex_unlock(&watch_lock);
	return rc == 0 ? 0 : -1;
}

void cairo_timeslice_stop(void)
{
	pthread_mutex_lock(&watch_lock);
	bool was = watching;
	watching = false;
	pthread_mutex_unlock(&watch_lock);
	if (was) {
		atomic_store(&watch_ended, true);
		pthread_kill(watcher, SLICE_SIGNAL);
		pthread_join(watcher, NULL);
		sem_destroy(&watcher_named);
	}
}

// Cairo\Internal\endSlice() parks the fiber unless the code that runs is
// Cairo's own: whether it did.
static bool give_way(zend_string *file)
{
	OWN_ARGS(args, 2);
	OWN_VAL(ret);
	if (file != NULL) {
		val_set_str_shared(arg(args, 0), file);
	} else {
		ZVAL_NULL(arg(args, 0));
	}
	ZVAL_DOUBLE(arg(args, 1), (double)slice_ns / 1e9);
	int tid = cairo_thread_id();
	// The fiber can be anywhere, also between a call and the read of its
	// error: the state of that error goes with it. With no memory to keep
	// it in, the fiber keeps its turn.
	cairo_last_errors *own = cairo_last_errors_take();
	if (own != NULL) {
		gave_way = EG(current_fiber_context);
		atomic_fetch_add(&behind[tid], 1);
		own_call("Cairo\\Internal\\endSlice", args, &ret);
		atomic_fetch_sub(&behind[tid], 1);
		// A fiber that PHP destroys while it waits comes back here to
		// unwind, inside whatever code let go of it: the thread's state is
		// that code's then.
		zend_fiber *fiber = EG(active_fiber);
		cairo_last_errors_end(own, fiber == NULL || (fiber->flags & ZEND_FIBER_FLAG_DESTROYED) == 0);
	}
	return Z_TYPE_P(val_of(&ret)) == IS_TRUE;
}

// What the thread says of a slice it did not end.
static void leave(int tid, int state)
{
	int asked = NOT_ASKED;   // unless the watcher has asked again meanwhile
	atomic_compare_exchange_strong(&slice_over[tid], &asked, state);
}

// How often in a row the thread asks itself again where C code is on the
// stack of the fiber (CAIRO_GIVES_WAY_AFTER_RETURN). An ask that was dropped
// there was the watcher's to make again, a millisecond later and then less
// and less often, and it came inside the next call of the same kind as
// likely as not: a loop that reads its rows through __get() spends nearly
// all its time in there, and a request of 90 ms of it gave way 1 time in
// its 18 slices. The bound is for a call that is long (a sort's comparisons)
// and for compiled code that takes the interrupt at one opcode again.
// Never before PHP 8.4: there the VM looks at the flag again as the
// interrupt returns, before an opcode has run (zend_interrupt_helper ends
// in ZEND_VM_ENTER()), so every one of the asks came back at the same place.
// The watcher asks there, every millisecond.
#if PHP_VERSION_ID >= 80400
enum { AGAIN_AT_MOST = 64 };
#else
enum { AGAIN_AT_MOST = 0 };
#endif
static __thread int again;
// CAIRO_GIVES_WAY_AFTER_CALL answers in a row: one is followed by the place
// where the fiber gives way, so many mean that compiled code takes the
// interrupt at the call again with no step on (the watcher then asks).
static __thread int calls;

// The thread's interrupt. The fiber that had its slice may have waited or
// ended since the watcher looked: the one that runs in its place has had no slice
// yet and is left alone.
static void cairo_timeslice_interrupt(int tid)
{
	int asked = ASKED;
	if (!atomic_compare_exchange_strong(&slice_over[tid], &asked, NOT_ASKED) || cairo_fiber_ran() < slice_of(tid) / 2) {
		again = calls = 0;
		return;
	}
	zend_string *file;
	int may = cairo_fiber_may_give_way(&file);
	if (may != CAIRO_GIVES_WAY_AFTER_CALL) {
		calls = 0;
	}
	if (may == CAIRO_GIVES_WAY_AFTER_RETURN && again++ < AGAIN_AT_MOST) {
		leave(tid, ASKED);
		zend_atomic_bool_store_ex(&EG(vm_interrupt), true);
		return;
	}
	again = 0;
	switch (may) {
	case CAIRO_GIVES_WAY:
		if (!give_way(file)) {
			leave(tid, REFUSED);
		}
		break;
	case CAIRO_GIVES_WAY_AFTER_CALL:
		// PHP goes on with the opcode of the call, and takes an interrupt
		// that is asked for here at its next place for one. Not for ever:
		// past AGAIN_AT_MOST in a row the watcher asks, as for SOON.
		if (calls++ < AGAIN_AT_MOST) {
			leave(tid, ASKED);
			zend_atomic_bool_store_ex(&EG(vm_interrupt), true);
		} else {
			calls = 0;
			leave(tid, SOON);
		}
		break;
	case CAIRO_GIVES_WAY_SOON:
		// Asked for here, PHP could take it again before the opcode that is
		// next has run, and again: the watcher asks.
		leave(tid, SOON);
		break;
	case CAIRO_GIVES_WAY_AFTER_RETURN:
		leave(tid, AGAIN_AT_MOST > 0 ? REFUSED : SOON);
		break;
	default:
		leave(tid, REFUSED);
	}
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_cairo_last_errors_forget, 0, 0, IS_VOID, 0)
ZEND_END_ARG_INFO()

// cairo_error_handler_stays(): void. The error handler that a program has set
// by now is that of the requests which its own thread answers.
static PHP_FUNCTION(cairo_error_handler_stays)
{
	ZEND_PARSE_PARAMETERS_NONE();
	cairo_own_handlers_stay();
}

static const zend_function_entry timeslice_functions[] = {
	PHP_FE(cairo_timeslice_thread, arginfo_cairo_timeslice_thread)
	PHP_FE(cairo_last_errors_forget, arginfo_cairo_last_errors_forget)
	PHP_FE(cairo_error_handler_stays, arginfo_cairo_last_errors_forget)
	PHP_FE_END
};

static void timeslice_request_end(void)
{
	cairo_timeslice_thread_end();
	cairo_own_handlers_request_end();
}

const cairo_extension cairo_timeslice = {
	.request_end = timeslice_request_end,
	.turn = timeslice_turn,
	.request_shutdown = cairo_last_errors_shutdown,
	.request_keeps = &cairo_last_errors_state,
	.interrupt = cairo_timeslice_interrupt,
	.functions = timeslice_functions,
};
