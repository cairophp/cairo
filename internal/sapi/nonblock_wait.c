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

#include "nonblock.h"
#include "pending.h"

static __thread zend_function *pause_fn;   // Hooks::pause
static __thread zend_function *wait_fds_fn, *hand_off_fn, *closing_fn, *closed_fn;   // Hooks::waitFds, handOff, closing and closed of this PHP request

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
	bool shared = false;
	for (nfds_t i = 0; i < n; i++) {
		if (fds[i].fd < 0) {
			continue;
		}
		shared = shared || cairo_socket_armed(fds[i].fd);
		zend_long ev = ((fds[i].events & (POLLIN | POLLPRI)) ? 1 : 0) | ((fds[i].events & POLLOUT) ? 2 : 0);
		zval *old = zend_hash_index_find(Z_ARRVAL(args[0]), (zend_ulong)fds[i].fd);
		if (old != NULL) {
			ZVAL_LONG(old, Z_LVAL_P(old) | ev);
		} else {
			add_index_long(&args[0], (zend_ulong)fds[i].fd, ev == 0 ? 1 : ev);
		}
	}
	if (shared) {
		nb_report_shared();
	}
	ZVAL_DOUBLE(&args[1], ms < 0 ? -1.0 : ms / 1000.0);
	ZVAL_UNDEF(&retval);
	inside me = {fds, n, libraries};
	if (!(flags & NB_RAW)) {
		libraries = &me;
	}
	zend_call_known_function(fn, NULL, fn->common.scope, &retval, 2, args, NULL);
	left(&me);
	zval_ptr_dtor(&args[0]);
	int out = EG(exception) != NULL ? NB_ENDED : Z_TYPE(retval) == IS_LONG ? (int)Z_LVAL(retval) : NB_DECLINED;
	zval_ptr_dtor(&retval);
	if (out == NB_CLOSED) {
		errno = saved;
		return NB_ENDED;
	}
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

// ---- a descriptor that is closed under a wait ----

// Calls Hooks' method fn with arg and returns the integer it answers, or 0.
// An extension gives a connection up with its exception on the way.
static long hooks_call(zend_function *fn, long arg)
{
	int saved = errno;
	cairo_pending pending = cairo_pending_aside();
	zval zarg, retval;
	ZVAL_LONG(&zarg, arg);
	ZVAL_UNDEF(&retval);
	zend_call_known_function(fn, NULL, fn->common.scope, &retval, 1, &zarg, NULL);
	long answer = Z_TYPE(retval) == IS_LONG ? (long)Z_LVAL(retval) : 0;
	zval_ptr_dtor(&retval);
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

// ---- a pause that no context ends ----

bool nb_can_pause(void)
{
	return tsrm_get_ls_cache() != NULL && EG(active_fiber) != NULL
		&& !(EG(active_fiber)->flags & ZEND_FIBER_FLAG_DESTROYED) && !zend_fiber_switch_blocked();
}

bool nb_pause(int ms)
{
	if (!nb_can_pause()) {
		return false;
	}
	int saved = errno;
	zend_function *fn = hooks_method(&pause_fn, ZEND_STRL("pause"));
	bool paused = fn != NULL && hooks_call(fn, ms) == 1;
	errno = saved;
	return paused;
}

// ---- a call that Go makes ----

int nb_handoff(int call, int fd, int arg)
{
	zend_function *fn = EG(exception) != NULL ? NULL : hooks_method(&hand_off_fn, ZEND_STRL("handoff"));
	if (fn == NULL) {
		return NB_NOT_MADE;
	}
	zval args[3], retval;
	ZVAL_LONG(&args[0], call);
	ZVAL_LONG(&args[1], fd);
	ZVAL_LONG(&args[2], arg);
	ZVAL_UNDEF(&retval);
	zend_call_known_function(fn, NULL, fn->common.scope, &retval, 3, args, NULL);
	zend_long err = Z_TYPE(retval) == IS_LONG ? Z_LVAL(retval) : -1;
	zval_ptr_dtor(&retval);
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

void nb_wait_request_end(void)
{
	wait_fds_fn = hand_off_fn = closing_fn = closed_fn = pause_fn = NULL;
	libraries = NULL;   // the stacks of the request's fibers go with it
}
