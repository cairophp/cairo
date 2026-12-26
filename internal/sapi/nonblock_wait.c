// How a listed extension's call waits (nonblock.c): the fiber parks on the
// thread's epoll until the descriptors are ready, or, for a call that has
// no descriptor to wait on (a file lock, a sync), Go makes the call while
// the fiber is parked.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <errno.h>
#include <sys/socket.h>
#include <sys/syscall.h>
#include <unistd.h>

#include <php.h>
#include <zend_exceptions.h>
#include <zend_fibers.h>

#include "hooks.h"
#include "nonblock.h"
#include "pending.h"
#include "own.h"

// Hooks::waitFds, handOff, closing and closed of this PHP request.
REQUEST_PTR(zend_function *, wait_fds_fn);
REQUEST_PTR(zend_function *, hand_off_fn);
REQUEST_PTR(zend_function *, closing_fn);
REQUEST_PTR(zend_function *, closed_fn);

// A wait of a library that is under way, on the stack of its fiber: its
// connection is not PHP code's, and the library alone knows what to do
// when it fails (nb_closing()).
typedef struct inside {
	const struct pollfd *fds;
	nfds_t n;
	struct inside *next;
} inside;

static __thread inside *libraries;

static void left(const inside *me)
{
	for (inside **l = &libraries; *l != NULL; l = &(*l)->next) {
		if (*l == me) {
			*l = me->next;
			return;
		}
	}
}

static bool library_waits_on(int fd)
{
	for (const inside *l = libraries; l != NULL; l = l->next) {
		for (nfds_t i = 0; i < l->n; i++) {
			if (l->fds[i].fd == fd) {
				return true;
			}
		}
	}
	return false;
}

static zend_function *hooks_method(zend_function **cache, const char *name, size_t len)
{
	if (*cache == NULL) {
		OWN_STR(cls);
		str_set_lit(&cls, "Cairo\\Internal\\Hooks");
		zend_class_entry *hooks = zend_lookup_class(str_of(&cls));
		*cache = hooks == NULL ? NULL : zend_hash_str_find_ptr(&hooks->function_table, name, len);
	}
	return *cache;
}

// The wait itself: what it holds is let go of before the caller puts errno
// back.
static int park(zend_function *fn, const struct pollfd *fds, nfds_t n, int ms, int flags)
{
	OWN_ARGS(args, 2);
	OWN_VAL(retval);
	array_init_size(arg(args, 0), (uint32_t)n);
	bool shared = false;
	for (nfds_t i = 0; i < n; i++) {
		if (fds[i].fd < 0) {
			continue;
		}
		shared = shared || cairo_socket_armed(fds[i].fd);
		zend_long ev = ((fds[i].events & (POLLIN | POLLPRI)) ? 1 : 0) | ((fds[i].events & POLLOUT) ? 2 : 0);
		zval *old = zend_hash_index_find(Z_ARRVAL_P(arg(args, 0)), (zend_ulong)fds[i].fd);
		if (old != NULL) {
			ZVAL_LONG(old, Z_LVAL_P(old) | ev);
		} else {
			add_index_long(arg(args, 0), (zend_ulong)fds[i].fd, ev == 0 ? 1 : ev);
		}
	}
	if (shared) {
		nb_report_shared();
	}
	ZVAL_DOUBLE(arg(args, 1), ms < 0 ? -1.0 : ms / 1000.0);
	inside me = {fds, n, libraries};
	if (!(flags & NB_RAW)) {
		libraries = &me;
	}
	// me is on this fiber's stack, and a fatal error on the way has PHP free
	// the stack while code of the app still runs: it is taken off first.
	zend_try {
		own_call_known(fn, NULL, args, &retval);
	} zend_catch {
		left(&me);
		zend_bailout();
	} zend_end_try();
	left(&me);
	const zval *answer = val_of(&retval);
	int out = EG(exception) != NULL ? NB_ENDED : Z_TYPE_P(answer) == IS_LONG ? (int)Z_LVAL_P(answer) : NB_DECLINED;
	if (out == NB_CLOSED) {
		return NB_ENDED;
	}
	if (out == NB_ENDED && !(flags & NB_RAW)) {
		// What the library asked is still answered: on a connection that is
		// cut, nobody takes that answer for the next one.
		for (nfds_t i = 0; i < n; i++) {
			if (fds[i].fd >= 0) {
				cairo_hook_cut(fds[i].fd);
			}
		}
	}
	return out;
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
	int out = fn == NULL ? NB_DECLINED : park(fn, fds, n, ms, flags);
	errno = saved;
	return out;
}

// ---- a descriptor that is closed under a wait ----

static long answer_of(zend_function *fn, long number)
{
	OWN_ARGS(args, 1);
	OWN_VAL(retval);
	ZVAL_LONG(arg(args, 0), number);
	own_call_known(fn, NULL, args, &retval);
	return Z_TYPE_P(val_of(&retval)) == IS_LONG ? (long)Z_LVAL_P(val_of(&retval)) : 0;
}

// Calls Hooks' method fn with a number and returns the integer it answers,
// or 0. An extension gives a connection up with its exception on the way.
static long hooks_call(zend_function *fn, long number)
{
	int saved = errno;
	cairo_pending pending = cairo_pending_aside();
	long answer = answer_of(fn, number);
	cairo_pending_back(pending);
	errno = saved;
	return answer;
}

long nb_closing(int fd)
{
	if (tsrm_get_ls_cache() == NULL || zend_fiber_switch_blocked() || library_waits_on(fd)) {
		return 0;
	}
	zend_function *fn = hooks_method(&closing_fn, ZEND_STRL("closing"));
	return fn == NULL ? 0 : hooks_call(fn, fd);
}

void nb_closed(long wait)
{
	zend_function *fn = hooks_method(&closed_fn, ZEND_STRL("closed"));
	if (fn != NULL) {
		hooks_call(fn, wait);
	}
}

// ---- a call that Go makes ----

int nb_handoff(int call, int fd, int number)
{
	zend_function *fn = EG(exception) != NULL ? NULL : hooks_method(&hand_off_fn, ZEND_STRL("handoff"));
	if (fn == NULL) {
		return NB_NOT_MADE;
	}
	OWN_ARGS(args, 3);
	OWN_VAL(retval);
	ZVAL_LONG(arg(args, 0), call);
	ZVAL_LONG(arg(args, 1), fd);
	ZVAL_LONG(arg(args, 2), number);
	own_call_known(fn, NULL, args, &retval);
	zend_long err = Z_TYPE_P(val_of(&retval)) == IS_LONG ? Z_LVAL_P(val_of(&retval)) : -1;
	if (EG(exception) != NULL) {
		errno = ECANCELED;
		return -1;
	}
	if (err < 0) {
		return NB_NOT_MADE;
	}
	errno = (int)err;
	return err == 0 ? 0 : -1;
}

void nb_wait_stacks_freed(void)
{
	libraries = NULL;
}

void nb_wait_request_end(void)
{
	nb_wait_stacks_freed();   // of the fibers that waited since
}
