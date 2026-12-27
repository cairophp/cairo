// Cairo's curl hook.
//
// PHP's curl_exec() ends in curl_easy_perform(), which blocks the thread while
// libcurl polls its sockets. Cairo defines curl_easy_perform in the binary, so
// libphp's call resolves here first (the executable is searched before
// libcurl). Inside a request fiber, the transfer runs on a private curl multi
// handle, and every wait for curl's sockets suspends the fiber while the
// thread's loop watches them (Cairo\Internal\Hooks::waitSet). curl names those sockets through
// its socket callback, never through an fd_set: a busy server's descriptors
// pass FD_SETSIZE (1024), and curl_multi_fdset() silently leaves those out. Everything else in curl_exec()
// stays PHP's own, so curl_getinfo(), curl_error() and the write and header
// callbacks behave as usual. Outside a fiber, the real libcurl function runs.
//
// curl_multi_select() (Guzzle's CurlMultiHandler, parallel curl code) ends in
// curl_multi_wait(), which Cairo defines the same way: inside a request fiber
// the wait for the multi handle's sockets suspends only that fiber.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <dlfcn.h>
#include <poll.h>
#include <stdint.h>
#include <stdlib.h>
#include <sys/select.h>

#include <php.h>
#include <curl/curl.h>

#include "curl_hook.h"
#include "hooks.h"
#include "own.h"

// In the static binary (scripts/build-static.sh) libcurl is linked in, so the
// executable cannot simply define curl's functions over the library's. There
// the linker renames calls instead (-Wl,--wrap=curl_easy_perform,
// curl_multi_wait and curl_easy_cleanup): callers reach
// __wrap_curl_easy_perform here, and __real_curl_easy_perform is libcurl's own.
#ifdef CAIRO_STATIC_CURL
#define CAIRO_HOOK(name) __wrap_##name
CURLcode __real_curl_easy_perform(CURL *easy);
CURLMcode __real_curl_multi_wait(CURLM *multi, struct curl_waitfd extra[], unsigned int extra_nfds, int timeout_ms, int *numfds);
void __real_curl_easy_cleanup(CURL *easy);
#else
#define CAIRO_HOOK(name) name
#endif

typedef CURLcode (*easy_perform_fn)(CURL *);

static CURLcode real_easy_perform(CURL *easy)
{
#ifdef CAIRO_STATIC_CURL
	return __real_curl_easy_perform(easy);
#endif
	static easy_perform_fn real = NULL;
	if (real == NULL) {
		real = (easy_perform_fn)dlsym(RTLD_NEXT, "curl_easy_perform");
		if (real == NULL) {
			return CURLE_FAILED_INIT;
		}
	}
	return real(easy);
}

typedef CURLMcode (*multi_wait_fn)(CURLM *, struct curl_waitfd[], unsigned int, int, int *);

static CURLMcode real_multi_wait(CURLM *multi, struct curl_waitfd extra[], unsigned int extra_nfds, int timeout_ms, int *numfds)
{
#ifdef CAIRO_STATIC_CURL
	return __real_curl_multi_wait(multi, extra, extra_nfds, timeout_ms, numfds);
#endif
	static multi_wait_fn real = NULL;
	if (real == NULL) {
		real = (multi_wait_fn)dlsym(RTLD_NEXT, "curl_multi_wait");
		if (real == NULL) {
			return CURLM_INTERNAL_ERROR;
		}
	}
	return real(multi, extra, extra_nfds, timeout_ms, numfds);
}

typedef void (*easy_cleanup_fn)(CURL *);

static void real_easy_cleanup(CURL *easy)
{
#ifdef CAIRO_STATIC_CURL
	__real_curl_easy_cleanup(easy);
	return;
#endif
	static easy_cleanup_fn real = NULL;
	if (real == NULL) {
		real = (easy_cleanup_fn)dlsym(RTLD_NEXT, "curl_easy_cleanup");
		if (real == NULL) {
			return;
		}
	}
	real(easy);
}

// A hooked transfer runs on a multi handle, and a multi handle keeps the
// connections its transfers opened. Each easy handle keeps its own multi
// handle, so the next curl_exec() on it reuses the kept-alive connection,
// as curl_easy_perform() would. It is the handle's until curl_easy_cleanup().
// PHP objects never cross threads, so the table is per thread.
#define CAIRO_MULTI_BUCKETS 256

// A socket curl wants watched, and for what (CURL_POLL_IN, _OUT, _INOUT).
struct curl_sock {
	curl_socket_t fd;
	int what;
};

// libc's memory: a socket joins the list inside curl's callback, where
// PHP's error for want of memory would be a jump across curl's code.
LIBC_SLOT(struct easy_multi, multi_slot);
struct easy_multi {
	CURL *easy;
	CURLM *multi;
	LIBC_LIST(struct curl_sock) socks;   // kept up to date by track_socket()
	multi_slot next;
};

static __thread multi_slot easy_multis[CAIRO_MULTI_BUCKETS];

// Multi handles whose easy handle was closed, kept with their open
// connections for the thread's next new easy handle. Code that makes a handle
// per request (Laravel's Http client, a new Guzzle client each call) then
// reuses connections as code that keeps one handle does. At most
// CAIRO_SPARE_MULTIS per thread, each with curl's own cap on connections.
#define CAIRO_SPARE_MULTIS 4

static __thread multi_slot spare_multis;
static __thread int nspare;

// Closes what m holds. m itself goes with its owner.
static void easy_multi_end(struct easy_multi *m)
{
	curl_multi_cleanup(m->multi);
	libc_list_drop(&m->socks);
}

// Closes the thread's spare multi handles, when its PHP request ends.
static void cairo_curl_request_end(void)
{
	while (libc_in(spare_multis) != NULL) {
		OWN_LIBC_ONE(struct easy_multi, m);
		libc_take(m, spare_multis);
		libc_move(spare_multis, libc_at(m).next);
		easy_multi_end(&libc_at(m));
	}
	nspare = 0;
}

const cairo_extension cairo_curl_hook = {.request_end = cairo_curl_request_end};

static multi_slot *easy_multi_slot(CURL *easy)
{
	multi_slot *p = &easy_multis[((uintptr_t)easy >> 4) % CAIRO_MULTI_BUCKETS];
	while (libc_in(*p) != NULL && libc_in(*p)->easy != easy) {
		p = &libc_in(*p)->next;
	}
	return p;
}

// CURLMOPT_SOCKETFUNCTION: curl says which sockets to watch. It is called from
// curl_multi_socket_action(), so the list is current whenever we wait.
static int track_socket(CURL *easy, curl_socket_t fd, int what, void *userp, void *socketp)
{
	(void)easy;
	(void)socketp;
	struct easy_multi *m = userp;
	for (uint32_t i = 0; i < libc_list_count(&m->socks); i++) {
		if (libc_list_at(&m->socks, i).fd == fd) {
			if (what == CURL_POLL_REMOVE) {
				libc_list_take(&m->socks, i);
			} else {
				libc_list_at(&m->socks, i).what = what;
			}
			return 0;
		}
	}
	if (what == CURL_POLL_REMOVE) {
		return 0;
	}
	struct curl_sock sock = {.fd = fd, .what = what};
	return libc_list_push(&m->socks, sock) ? 0 : -1;   // -1: curl fails the transfer
}

static struct easy_multi *easy_multi_get(CURL *easy)
{
	multi_slot *p = easy_multi_slot(easy);
	if (libc_in(*p) != NULL) {
		return libc_in(*p);
	}
	OWN_LIBC_ONE(struct easy_multi, m);
	if (libc_in(spare_multis) != NULL) {
		libc_take(m, spare_multis);
		libc_move(spare_multis, libc_at(m).next);
		nspare--;
	} else {
		if (!libc_one(m)) {
			return NULL;
		}
		CURLM *multi = curl_multi_init();
		if (multi == NULL
			|| curl_multi_setopt(multi, CURLMOPT_SOCKETFUNCTION, track_socket) != CURLM_OK
			|| curl_multi_setopt(multi, CURLMOPT_SOCKETDATA, &libc_at(m)) != CURLM_OK) {
			if (multi != NULL) {
				curl_multi_cleanup(multi);
			}
			return NULL;
		}
		libc_at(m).multi = multi;
	}
	libc_at(m).easy = easy;
	libc_keep(*p, m);   // the end of its chain, which held nothing
	return libc_in(*p);
}

void CAIRO_HOOK(curl_easy_cleanup)(CURL *easy)
{
	multi_slot *p = easy_multi_slot(easy);
	if (libc_in(*p) != NULL) {
		OWN_LIBC_ONE(struct easy_multi, m);
		libc_take(m, *p);
		libc_move(*p, libc_at(m).next);
		if (nspare < CAIRO_SPARE_MULTIS) {
			libc_at(m).easy = NULL;
			libc_move(libc_at(m).next, spare_multis);
			libc_keep(spare_multis, m);
			nspare++;
		} else {
			easy_multi_end(&libc_at(m));
		}
	}
	real_easy_cleanup(easy);
}

// Suspends the fiber until a descriptor in read (an array of ints) is
// readable, one in write is writable, or the timeout passes (ms, < 0: none).
// Takes both arrays. Returns 1 when it waited (or timed out), 0 when the
// runtime declined (hooks off, not a Cairo fiber), -1 when an exception was
// thrown.
static int wait_fds(zval *read, zval *write, long timeout_ms)
{
	OWN_ARGS(args, 3);
	val_move(arg(args, 0), read);
	val_move(arg(args, 1), write);
	ZVAL_DOUBLE(arg(args, 2), timeout_ms < 0 ? -1.0 : (double)timeout_ms / 1000.0);
	OWN_VAL(retval);
	if (!own_call("Cairo\\Internal\\Hooks::waitSet", args, &retval)) {
		return EG(exception) != NULL ? -1 : 0;
	}
	return Z_TYPE_P(val_of(&retval)) == IS_LONG && (int)Z_LVAL_P(val_of(&retval)) != 0 ? 1 : 0;
}

// While curl has no socket (it is resolving a name, or between connection
// attempts), poll again soon rather than wait for a socket that is not there.
static long between_sockets(long timeout_ms)
{
	return timeout_ms < 0 || timeout_ms > 100 ? 100 : timeout_ms;
}

// Waits for the sockets a hooked transfer's own multi handle watches.
static int wait_tracked(struct easy_multi *m, long timeout_ms)
{
	OWN_VAL(read);
	OWN_VAL(write);
	array_init(val_of(&read));
	array_init(val_of(&write));
	uint32_t n = libc_list_count(&m->socks);
	for (uint32_t i = 0; i < n; i++) {
		struct curl_sock sock = libc_list_at(&m->socks, i);
		if (sock.what & CURL_POLL_IN) {
			add_next_index_long(val_of(&read), sock.fd);
		}
		if (sock.what & CURL_POLL_OUT) {
			add_next_index_long(val_of(&write), sock.fd);
		}
	}
	return wait_fds(val_of(&read), val_of(&write), n == 0 ? between_sockets(timeout_ms) : timeout_ms);
}

// Lets curl act on each of its sockets that is ready now, then on a timeout
// that is due. Updates *running.
static CURLMcode drive(struct easy_multi *m, int *running)
{
	CURLMcode mc = CURLM_OK;
	// curl edits the list while it acts: walking down, a removal only moves
	// an already visited entry into place, and additions wait for the next round.
	for (uint32_t i = libc_list_count(&m->socks); mc == CURLM_OK && i-- > 0;) {
		if (i >= libc_list_count(&m->socks)) {
			continue;
		}
		struct curl_sock sock = libc_list_at(&m->socks, i);
		struct pollfd p = {.fd = sock.fd, .events = 0};
		if (sock.what & CURL_POLL_IN) {
			p.events |= POLLIN;
		}
		if (sock.what & CURL_POLL_OUT) {
			p.events |= POLLOUT;
		}
		if (poll(&p, 1, 0) <= 0) {
			continue;
		}
		int ev = 0;
		if (p.revents & (POLLIN | POLLHUP)) {
			ev |= CURL_CSELECT_IN;
		}
		if (p.revents & POLLOUT) {
			ev |= CURL_CSELECT_OUT;
		}
		if (p.revents & (POLLERR | POLLNVAL)) {
			ev |= CURL_CSELECT_ERR;
		}
		mc = curl_multi_socket_action(m->multi, p.fd, ev, running);
	}
	long timeout_ms = -1;
	if (mc == CURLM_OK && curl_multi_timeout(m->multi, &timeout_ms) == CURLM_OK && timeout_ms == 0) {
		mc = curl_multi_socket_action(m->multi, CURL_SOCKET_TIMEOUT, 0, running);
	}
	return mc;
}

#if LIBCURL_VERSION_NUM >= 0x080800
// The descriptors curl waits on, into the two arrays: whether there is one.
// The room for curl's answer is let go of before the fiber waits.
static int multi_fds(CURLM *multi, zval *read, zval *write)
{
	unsigned int size = 32, n = 0;
	OWN_LIBC_MEM(struct curl_waitfd, ufds);
	CURLMcode mc = CURLM_OUT_OF_MEMORY;
	do {
		size *= 2;
		if (!libc_mem_new(ufds, size)) {
			break;
		}
		mc = curl_multi_waitfds(multi, libc_mem_span(ufds), &n);
	} while (mc == CURLM_OUT_OF_MEMORY && size < 1024);
	if (mc != CURLM_OK) {
		return 0;
	}
	for (unsigned int i = 0; i < n; i++) {
		struct curl_waitfd fd = libc_mem_at(ufds, i);
		if (fd.events & (CURL_WAIT_POLLIN | CURL_WAIT_POLLPRI)) {
			add_next_index_long(read, fd.fd);
		}
		if (fd.events & CURL_WAIT_POLLOUT) {
			add_next_index_long(write, fd.fd);
		}
	}
	return n > 0;
}
#endif

// Waits for the sockets of a multi handle PHP owns (curl_multi_select()).
// Cairo cannot set a socket callback there, so it asks curl for the
// descriptors: curl_multi_waitfds() (libcurl 8.8) sees all of them, while
// curl_multi_fdset() on older libcurl misses those past FD_SETSIZE.
static int wait_multi(CURLM *multi, long timeout_ms)
{
	OWN_VAL(read);
	OWN_VAL(write);
	array_init(val_of(&read));
	array_init(val_of(&write));
	int any = 0;
#if LIBCURL_VERSION_NUM >= 0x080800
	any = multi_fds(multi, val_of(&read), val_of(&write));
#else
	fd_set r, w, e;
	int maxfd = -1;
	FD_ZERO(&r);
	FD_ZERO(&w);
	FD_ZERO(&e);
	if (curl_multi_fdset(multi, &r, &w, &e, &maxfd) == CURLM_OK) {
		for (int fd = 0; fd <= maxfd; fd++) {
			if (FD_ISSET(fd, &r) || FD_ISSET(fd, &e)) {
				add_next_index_long(val_of(&read), fd);
			}
			if (FD_ISSET(fd, &w)) {
				add_next_index_long(val_of(&write), fd);
			}
		}
		any = maxfd >= 0;
	}
#endif
	return wait_fds(val_of(&read), val_of(&write), any ? timeout_ms : between_sockets(timeout_ms));
}

// Whether the call comes from a fiber. A thread that a library started by
// itself is no PHP thread and has no PHP state to ask: its calls are curl's own.
static int in_fiber(void)
{
	return tsrm_get_ls_cache() != NULL && cairo_hook_fiber();
}

CURLcode CAIRO_HOOK(curl_easy_perform)(CURL *easy)
{
	if (!in_fiber()) {
		return real_easy_perform(easy);
	}
	struct easy_multi *m = easy_multi_get(easy);
	if (m == NULL || curl_multi_add_handle(m->multi, easy) != CURLM_OK) {
		return real_easy_perform(easy);
	}

	CURLcode result = CURLE_OK;
	int running = 1;
	int hooked = 1;
	CURLMcode mc = curl_multi_socket_action(m->multi, CURL_SOCKET_TIMEOUT, 0, &running);
	while (mc == CURLM_OK && running) {
		long timeout_ms = -1;
		curl_multi_timeout(m->multi, &timeout_ms);
		if (timeout_ms != 0) {
			int waited = hooked ? wait_tracked(m, timeout_ms) : 0;
			if (waited < 0) {
				// The request's deadline passed (or it was cancelled): stop the
				// transfer; the exception propagates out of curl_exec().
				result = CURLE_ABORTED_BY_CALLBACK;
				break;
			}
			if (waited == 0) {
				hooked = 0;   // declined: wait the blocking way from now on
				int numfds = 0;
				real_multi_wait(m->multi, NULL, 0, timeout_ms < 0 ? 1000 : (int)timeout_ms, &numfds);
			}
		}
		mc = drive(m, &running);
	}
	if (mc != CURLM_OK && result == CURLE_OK) {
		result = CURLE_FAILED_INIT;
	}

	if (result == CURLE_OK) {
		int pending = 0;
		CURLMsg *msg;
		while ((msg = curl_multi_info_read(m->multi, &pending)) != NULL) {
			if (msg->msg == CURLMSG_DONE && msg->easy_handle == easy) {
				result = msg->data.result;
			}
		}
	}
	curl_multi_remove_handle(m->multi, easy);
	return result;
}

CURLMcode CAIRO_HOOK(curl_multi_wait)(CURLM *multi, struct curl_waitfd extra[], unsigned int extra_nfds, int timeout_ms, int *numfds)
{
	// Extra descriptors are not something PHP passes; leave those to curl.
	if (!in_fiber() || extra_nfds != 0) {
		return real_multi_wait(multi, extra, extra_nfds, timeout_ms, numfds);
	}
	// Like curl, never wait past curl's own next timeout.
	long curl_timeout = -1;
	curl_multi_timeout(multi, &curl_timeout);
	long wait_ms = timeout_ms;
	if (curl_timeout >= 0 && (wait_ms < 0 || curl_timeout < wait_ms)) {
		wait_ms = curl_timeout;
	}
	if (wait_ms == 0) {
		return real_multi_wait(multi, NULL, 0, 0, numfds);
	}
	int waited = wait_multi(multi, wait_ms);
	if (waited == 0) {
		return real_multi_wait(multi, extra, extra_nfds, timeout_ms, numfds);
	}
	if (waited < 0) {
		// An exception (deadline, cancellation) is pending; it surfaces as
		// soon as curl_multi_select() returns to PHP.
		if (numfds != NULL) {
			*numfds = 0;
		}
		return CURLM_OK;
	}
	// The fiber woke up because a socket is ready or the time passed: a
	// non-blocking poll tells the caller how many descriptors are ready.
	return real_multi_wait(multi, NULL, 0, 0, numfds);
}
