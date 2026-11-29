// PROTOTYPE: how a listed extension's call waits (nonblock.c): the fiber
// parks on the thread's epoll until the descriptors are ready, or, for a
// call that has no descriptor to wait on (a file lock, a sync), a thread of
// Go's makes the system call itself while the fiber is parked.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <errno.h>
#include <pthread.h>
#include <sched.h>
#include <stdatomic.h>
#include <sys/socket.h>
#include <sys/syscall.h>
#include <unistd.h>

#include <php.h>

#include "nonblock.h"

static __thread zend_function *wait_fds_fn, *hand_off_fn;   // Hooks::waitFds and handOff of this PHP request

static zend_function *hooks_method(zend_function **cache, const char *name, size_t len)
{
	if (*cache == NULL) {
		zend_string *cls = zend_string_init(ZEND_STRL("Cairo\\Internal\\Hooks"), 0);
		zend_class_entry *hooks = zend_lookup_class(cls);
		zend_string_release(cls);
		*cache = hooks == NULL ? NULL : zend_hash_str_find_ptr(&hooks->function_table, name, len);
	}
	return *cache;
}

int nb_park(const struct pollfd *fds, nfds_t n, int ms, int flags)
{
	// PHP runs no function while an exception is pending (an extension
	// that cleans up after it threw): the call blocks as usual.
	if (EG(exception) != NULL) {
		return NB_DECLINED;
	}
	int saved = errno;
	zend_function *fn = hooks_method(&wait_fds_fn, ZEND_STRL("waitfds"));
	if (fn == NULL) {
		errno = saved;
		return NB_DECLINED;
	}
	zval args[2], retval;
	array_init_size(&args[0], (uint32_t)n);
	for (nfds_t i = 0; i < n; i++) {
		if (fds[i].fd < 0) {
			continue;
		}
		zend_long ev = ((fds[i].events & (POLLIN | POLLPRI)) ? 1 : 0) | ((fds[i].events & POLLOUT) ? 2 : 0);
		zval *old = zend_hash_index_find(Z_ARRVAL(args[0]), (zend_ulong)fds[i].fd);
		if (old != NULL) {
			ZVAL_LONG(old, Z_LVAL_P(old) | ev);
		} else {
			add_index_long(&args[0], (zend_ulong)fds[i].fd, ev == 0 ? 1 : ev);
		}
	}
	ZVAL_DOUBLE(&args[1], ms < 0 ? -1.0 : ms / 1000.0);
	ZVAL_UNDEF(&retval);
	zend_call_known_function(fn, NULL, fn->common.scope, &retval, 2, args, NULL);
	zval_ptr_dtor(&args[0]);
	int out = EG(exception) != NULL ? NB_ENDED : Z_TYPE(retval) == IS_LONG ? (int)Z_LVAL(retval) : NB_DECLINED;
	zval_ptr_dtor(&retval);
	if (out == NB_ENDED && !(flags & NB_RAW)) {
		// What the library asked is still answered: on a connection that is
		// shut, nobody takes that answer for the next one.
		for (nfds_t i = 0; i < n; i++) {
			if (fds[i].fd >= 0) {
				syscall(SYS_shutdown, fds[i].fd, SHUT_RDWR);
			}
		}
	}
	errno = saved;
	return out;
}

// ---- a system call that Go makes ----

// What a fiber leaves for Go while it is parked: on the fiber's stack,
// which stays where it is until Go's operation is over. Go gets only the
// ticket, so PHP code that asked for the operation itself could at most
// have a call made that a fiber is waiting for anyway.
typedef struct {
	uint64_t ticket;
	long nr, a[3];
	long ret;
	int err;
	atomic_int done;
} nb_job;

#define NB_JOBS 64
static pthread_mutex_t jobs_mu = PTHREAD_MUTEX_INITIALIZER;
static nb_job *jobs[NB_JOBS];
static uint64_t last_ticket;

// Takes job out of the table; false when Go has it already.
static bool job_take_back(const nb_job *job)
{
	bool found = false;
	pthread_mutex_lock(&jobs_mu);
	for (int i = 0; i < NB_JOBS; i++) {
		if (jobs[i] == job) {
			jobs[i] = NULL;
			found = true;
			break;
		}
	}
	pthread_mutex_unlock(&jobs_mu);
	return found;
}

void cairo_nb_run(uint64_t ticket)
{
	nb_job *job = NULL;
	pthread_mutex_lock(&jobs_mu);
	for (int i = 0; i < NB_JOBS; i++) {
		if (jobs[i] != NULL && jobs[i]->ticket == ticket) {
			job = jobs[i];
			jobs[i] = NULL;
			break;
		}
	}
	pthread_mutex_unlock(&jobs_mu);
	if (job == NULL) {
		return;
	}
	job->ret = syscall(job->nr, job->a[0], job->a[1], job->a[2]);
	job->err = errno;
	atomic_store(&job->done, 1);
}

long nb_handoff(long nr, long a0, long a1, long a2)
{
	nb_job job = {.nr = nr, .a = {a0, a1, a2}};
	zend_function *fn = EG(exception) != NULL ? NULL : hooks_method(&hand_off_fn, ZEND_STRL("handoff"));
	bool left = false;
	if (fn != NULL) {
		pthread_mutex_lock(&jobs_mu);
		for (int i = 0; i < NB_JOBS && !left; i++) {
			if (jobs[i] == NULL) {
				job.ticket = ++last_ticket;
				jobs[i] = &job;
				left = true;
			}
		}
		pthread_mutex_unlock(&jobs_mu);
	}
	if (!left) {
		return syscall(nr, a0, a1, a2);
	}
	zval arg, retval;
	ZVAL_LONG(&arg, (zend_long)job.ticket);
	ZVAL_UNDEF(&retval);
	zend_call_known_function(fn, NULL, fn->common.scope, &retval, 1, &arg, NULL);
	zval_ptr_dtor(&retval);
	if (job_take_back(&job)) {
		// Nobody took it. The context had ended: the call is not made. The
		// hooks are off: it blocks as usual.
		if (EG(exception) != NULL) {
			errno = ECANCELED;
			return -1;
		}
		return syscall(nr, a0, a1, a2);
	}
	// Go's operation ends after the call, and only then does the fiber run
	// again; this loop is for the day that changes.
	while (!atomic_load(&job.done)) {
		sched_yield();
	}
	errno = job.err;
	return job.ret;
}

void nb_wait_request_end(void)
{
	wait_fds_fn = hand_off_fn = NULL;
}
