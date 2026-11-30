// PROTOTYPE. A library's own lock, held by a fiber that waits.
//
// Some client libraries keep a mutex while they wait for their server
// (libldap on a handle, Microsoft's ODBC driver on a connection), or wait
// on a condition for something that another caller gives back (Oracle's
// session pool). With the extension listed `concurrent: true` the holder is
// a fiber that is parked, the second fiber waits for the lock in the
// kernel, with the whole thread, and the first can never come back to
// release it: the thread is frozen.
//
// The binary defines the two calls. A mutex that a fiber of this very
// thread holds is asked for again from the fiber, as a record lock is. A
// wait on a condition inside a listed concurrent call gives the mutex up,
// lets the other fibers run and comes back saying "look again", which every
// caller of pthread_cond_wait() must be ready for (a spurious wake-up).
//
// glibc only: who holds a mutex and which clock a condition has are read
// from glibc's own layout.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <dlfcn.h>   // and whether this is glibc

#ifdef __GLIBC__

#include <errno.h>
#include <pthread.h>
#include <sys/syscall.h>
#include <time.h>
#include <unistd.h>

#include <php.h>

#include "nonblock.h"

// glibc's own calls, the next definitions after the executable's.
static int (*real_lock)(pthread_mutex_t *);
static int (*real_wait)(pthread_cond_t *, pthread_mutex_t *);
static int (*real_clockwait)(pthread_cond_t *, pthread_mutex_t *, clockid_t, const struct timespec *);

static void find_real(void)
{
	if (real_clockwait == NULL) {
		real_lock = dlsym(RTLD_NEXT, "pthread_mutex_lock");
		real_wait = dlsym(RTLD_NEXT, "pthread_cond_wait");
		real_clockwait = dlsym(RTLD_NEXT, "pthread_cond_clockwait");
	}
}

static __thread pid_t tid;

static bool held_here(const pthread_mutex_t *m)
{
	if (tid == 0) {
		tid = (pid_t)syscall(SYS_gettid);
	}
	// An error-checking mutex answers its own holder itself.
	return m->__data.__owner == tid && (m->__data.__kind & 127) != PTHREAD_MUTEX_ERRORCHECK_NP;
}

int pthread_mutex_lock(pthread_mutex_t *m)
{
	int r = pthread_mutex_trylock(m);
	if (r != EBUSY) {
		return r;
	}
	for (int ms = 1; held_here(m) && nb_pause(ms); ms = ms < 16 ? ms * 2 : 16) {
		r = pthread_mutex_trylock(m);
		if (r != EBUSY) {
			return r;
		}
	}
	find_real();
	return real_lock(m);
}

// ---- conditions ----

// How long the fiber stays away before its caller looks again: 1 ms, then
// 2, 4, 8 and 16 while it is the same condition that is waited on.
static int away_ms(const pthread_cond_t *c)
{
	static __thread const pthread_cond_t *last;
	static __thread int ms;
	ms = c != last ? 1 : ms < 16 ? ms * 2 : 16;
	last = c;
	return ms;
}

// Milliseconds until at on clock, 0 when it has passed.
static int64_t until(clockid_t clock, const struct timespec *at)
{
	struct timespec now;
	clock_gettime(clock, &now);
	int64_t ms = (int64_t)(at->tv_sec - now.tv_sec) * 1000 + (at->tv_nsec - now.tv_nsec) / 1000000;
	return ms > 0 ? ms : 0;
}

// The wait of a listed concurrent call on a fiber. at: NULL for none.
static int wait_on_fiber(pthread_cond_t *c, pthread_mutex_t *m, clockid_t clock, const struct timespec *at)
{
	int ms = away_ms(c);
	if (at != NULL) {
		int64_t left = until(clock, at);
		if (left == 0) {
			return ETIMEDOUT;
		}
		ms = left < ms ? (int)left : ms;
	}
	pthread_mutex_unlock(m);
	nb_pause(ms);
	pthread_mutex_lock(m);
	return 0;
}

static bool on_fiber(void)
{
	return (nb_listed() & NB_CONCURRENT) && nb_can_pause();
}

int pthread_cond_wait(pthread_cond_t *c, pthread_mutex_t *m)
{
	find_real();
	return on_fiber() ? wait_on_fiber(c, m, 0, NULL) : real_wait(c, m);
}

int pthread_cond_clockwait(pthread_cond_t *c, pthread_mutex_t *m, clockid_t clock, const struct timespec *at)
{
	find_real();
	return on_fiber() ? wait_on_fiber(c, m, clock, at) : real_clockwait(c, m, clock, at);
}

int pthread_cond_timedwait(pthread_cond_t *c, pthread_mutex_t *m, const struct timespec *at)
{
	// The clock a condition was made with is the second bit of its count.
	return pthread_cond_clockwait(c, m, (c->__data.__wrefs & 2) ? CLOCK_MONOTONIC : CLOCK_REALTIME, at);
}

#endif
