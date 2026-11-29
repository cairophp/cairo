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
	wait_fds_fn = hand_off_fn = NULL;
}
