// PROTOTYPE: waits of any extension on the fiber, by the extension that runs.
//
// Cairo defines libc's waiting calls in its own binary: poll, select,
// epoll_wait, recv, send, read, write, connect, accept, waitpid and the
// sleeps. The dynamic linker binds every library's calls to the executable
// first (as for libpq_wait.c's poll), and a static binary has no other
// definition. Each call asks which PHP function runs now: an internal
// function knows the extension that declared it. When that extension (or
// that one function) is on the thread's list (cairo_nonblocking(), from
// App::nonBlocking() and the list in hooks.php) and a Cairo fiber runs, a
// call that would block parks the fiber on the thread's epoll
// (Hooks::waitFds) and is made once the descriptor is ready. Every other
// call, of every other thread, goes straight to the kernel: Go makes no libc
// calls for its own I/O.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <poll.h>
#include <signal.h>
#include <stdint.h>
#include <string.h>
#include <sys/epoll.h>
#include <sys/select.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

#include <php.h>
#include <ext/pdo/php_pdo_driver.h>

#include "hooks.h"
#include "nonblock.h"

// ---- libc's calls, made as system calls ----

static int real_ppoll(struct pollfd *fds, nfds_t n, int ms)
{
	struct timespec ts, *at = NULL;
	if (ms >= 0) {
		ts.tv_sec = ms / 1000;
		ts.tv_nsec = (long)(ms % 1000) * 1000000;
		at = &ts;
	}
	return (int)syscall(SYS_ppoll, fds, n, at, NULL, (size_t)(_NSIG / 8));
}
#define real_recvfrom(fd, b, n, f, a, l) ((ssize_t)syscall(SYS_recvfrom, fd, b, n, f, a, l))
#define real_sendto(fd, b, n, f, a, l) ((ssize_t)syscall(SYS_sendto, fd, b, n, f, a, l))
#define real_recvmsg(fd, m, f) ((ssize_t)syscall(SYS_recvmsg, fd, m, f))
#define real_sendmsg(fd, m, f) ((ssize_t)syscall(SYS_sendmsg, fd, m, f))
#define real_read(fd, b, n) ((ssize_t)syscall(SYS_read, fd, b, n))
#define real_write(fd, b, n) ((ssize_t)syscall(SYS_write, fd, b, n))
#define real_connect(fd, a, l) ((int)syscall(SYS_connect, fd, a, l))
#define real_accept4(fd, a, l, f) ((int)syscall(SYS_accept4, fd, a, l, f))
#define real_wait4(p, s, o, r) ((pid_t)syscall(SYS_wait4, p, s, o, r))
#define real_epoll_pwait(e, ev, n, t) ((int)syscall(SYS_epoll_pwait, e, ev, n, t, NULL, (size_t)(_NSIG / 8)))

static int real_nanosleep(const struct timespec *req, struct timespec *rem)
{
	return (int)syscall(SYS_nanosleep, req, rem);
}

// ---- the list ----

#define NB_MAX 64
typedef struct {
	int module;          // zend_module_entry.module_number
	char fn[96];         // "" for the whole extension, else a function or Class::method
	char driver[32];     // PDO entries ("pdo:pgsql"): the driver's name
} nb_entry;

static __thread nb_entry nb_list[NB_MAX];
static __thread int nb_count;
static __thread zend_function *wait_fds_fn;   // Hooks::waitFds of this PHP request

static int lower_eq(const char *a, size_t an, const char *b)
{
	size_t bn = strlen(b);
	if (an != bn) {
		return 0;
	}
	for (size_t i = 0; i < an; i++) {
		if (zend_tolower_ascii(a[i]) != zend_tolower_ascii(b[i])) {
			return 0;
		}
	}
	return 1;
}

static int fn_matches(const zend_function *fn, const char *want)
{
	const char *sep = strstr(want, "::");
	if (sep == NULL) {
		return fn->common.scope == NULL && lower_eq(ZSTR_VAL(fn->common.function_name), ZSTR_LEN(fn->common.function_name), want);
	}
	if (fn->common.scope == NULL) {
		return 0;
	}
	zend_string *cls = fn->common.scope->name;
	size_t cn = (size_t)(sep - want);
	if (ZSTR_LEN(cls) != cn || zend_binary_strncasecmp(ZSTR_VAL(cls), cn, want, cn, cn) != 0) {
		return 0;
	}
	return lower_eq(ZSTR_VAL(fn->common.function_name), ZSTR_LEN(fn->common.function_name), sep + 2);
}

static int driver_matches(zend_execute_data *ex, const char *driver)
{
	if (Z_TYPE(ex->This) != IS_OBJECT) {
		return 0;
	}
	zend_object *obj = Z_OBJ(ex->This);
	pdo_dbh_t *dbh = NULL;
	if (instanceof_function(obj->ce, php_pdo_get_dbh_ce())) {
		dbh = php_pdo_dbh_fetch_inner(obj);
	} else {
		// PDO has no getter for its statement class: walk to PDOStatement.
		for (const zend_class_entry *ce = obj->ce; ce != NULL; ce = ce->parent) {
			if (zend_string_equals_literal_ci(ce->name, "PDOStatement")) {
				dbh = php_pdo_stmt_fetch_object(obj)->dbh;
				break;
			}
		}
	}
	return dbh != NULL && dbh->driver != NULL
		&& lower_eq(dbh->driver->driver_name, dbh->driver->driver_name_len, driver);
}

// Whether a call now is a listed extension's, in a fiber: the check every
// interposed call makes first. errno stays as it was.
static int nb_listed(void)
{
	if (nb_count == 0 || tsrm_get_ls_cache() == NULL || EG(active_fiber) == NULL) {
		return 0;
	}
	zend_execute_data *ex = EG(current_execute_data);
	if (ex == NULL || ex->func == NULL || ex->func->type != ZEND_INTERNAL_FUNCTION) {
		return 0;
	}
	const zend_module_entry *m = ex->func->internal_function.module;
	if (m == NULL) {
		return 0;
	}
	for (int i = 0; i < nb_count; i++) {
		const nb_entry *e = &nb_list[i];
		if (e->module != m->module_number) {
			continue;
		}
		if (e->driver[0] != '\0' ? driver_matches(ex, e->driver) : (e->fn[0] == '\0' || fn_matches(ex->func, e->fn))) {
			return 1;
		}
	}
	return 0;
}

// cairo_nonblocking(array $names): int
// The thread's list: "ext", "ext:function", "ext:Class::method" or
// "pdo:driver". Names of extensions that are not loaded are left out; the
// number of entries kept is returned.
PHP_FUNCTION(cairo_nonblocking)
{
	HashTable *names;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_ARRAY_HT(names)
	ZEND_PARSE_PARAMETERS_END();
	nb_count = 0;
	zval *v;
	ZEND_HASH_FOREACH_VAL(names, v) {
		if (Z_TYPE_P(v) != IS_STRING || nb_count == NB_MAX) {
			continue;
		}
		const char *s = Z_STRVAL_P(v);
		const char *colon = strchr(s, ':');
		size_t mn = colon != NULL ? (size_t)(colon - s) : Z_STRLEN_P(v);
		if (mn == 0 || mn > 63) {
			continue;
		}
		char lname[64];
		for (size_t i = 0; i < mn; i++) {
			lname[i] = zend_tolower_ascii(s[i]);
		}
		lname[mn] = '\0';
		zend_module_entry *m = zend_hash_str_find_ptr(&module_registry, lname, mn);
		if (m == NULL) {
			continue;
		}
		nb_entry *e = &nb_list[nb_count];
		memset(e, 0, sizeof(*e));
		e->module = m->module_number;
		const char *rest = colon != NULL ? colon + 1 : "";
		if (strcmp(lname, "pdo") == 0 && *rest != '\0') {
			if (strlen(rest) >= sizeof(e->driver)) {
				continue;
			}
			strcpy(e->driver, rest);
		} else if (strlen(rest) < sizeof(e->fn)) {
			strcpy(e->fn, rest);
		} else {
			continue;
		}
		nb_count++;
	} ZEND_HASH_FOREACH_END();
	RETURN_LONG(nb_count);
}

// ---- parking ----

enum { NB_READY = 1, NB_DECLINED = 0, NB_TIMEOUT = -1, NB_ENDED = -2 };

// Parks the fiber until one of fds is ready or ms (-1: none) pass:
// Hooks::waitFds, which says ready, timed out, declined (block as usual) or
// threw (the context ended). errno stays as it was.
static int nb_park(const struct pollfd *fds, nfds_t n, int ms)
{
	int saved = errno;
	if (wait_fds_fn == NULL) {
		zend_string *name = zend_string_init(ZEND_STRL("Cairo\\Internal\\Hooks"), 0);
		zend_class_entry *hooks = zend_lookup_class(name);
		zend_string_release(name);
		wait_fds_fn = hooks == NULL ? NULL : zend_hash_str_find_ptr(&hooks->function_table, ZEND_STRL("waitfds"));
		if (wait_fds_fn == NULL) {
			return NB_DECLINED;
		}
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
	zend_call_known_function(wait_fds_fn, NULL, wait_fds_fn->common.scope, &retval, 2, args, NULL);
	zval_ptr_dtor(&args[0]);
	int out = EG(exception) != NULL ? NB_ENDED : Z_TYPE(retval) == IS_LONG ? (int)Z_LVAL(retval) : NB_DECLINED;
	zval_ptr_dtor(&retval);
	errno = saved;
	return out;
}

static int nb_park_one(int fd, short events, int ms)
{
	struct pollfd p = {.fd = fd, .events = events};
	return nb_park(&p, 1, ms);
}

static int is_nonblocking(int fd)
{
	int fl = (int)syscall(SYS_fcntl, fd, F_GETFL);
	return fl >= 0 && (fl & O_NONBLOCK) != 0;
}

static int64_t now_ms(void)
{
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (int64_t)ts.tv_sec * 1000 + ts.tv_nsec / 1000000;
}

// poll() for a listed call: ready descriptors at once, else the fiber
// parks until one is or the time is up.
static int nb_poll(struct pollfd *fds, nfds_t n, int ms)
{
	int r = real_ppoll(fds, n, 0);
	if (r != 0 || ms == 0) {
		return r;
	}
	int64_t end = ms < 0 ? -1 : now_ms() + ms;
	for (;;) {
		int left = end < 0 ? -1 : (int)(end - now_ms());
		if (end >= 0 && left <= 0) {
			return 0;
		}
		switch (nb_park(fds, n, left)) {
			case NB_DECLINED:
				return real_ppoll(fds, n, left);
			case NB_ENDED:
				errno = ECANCELED;
				return -1;
			case NB_TIMEOUT:
				return 0;
		}
		r = real_ppoll(fds, n, 0);
		if (r != 0) {
			return r;
		}
	}
}

// The socket or pipe fd would block: waits for it as a blocking call would.
// Returns 1 to make the call again, 0 to make it blocking, -1 (errno set)
// to fail it.
static int nb_wait_fd(int fd, short events)
{
	if (is_nonblocking(fd)) {
		errno = EAGAIN;
		return -1;
	}
	switch (nb_park_one(fd, events, -1)) {
		case NB_READY:
			return 1;
		case NB_ENDED:
			errno = ECANCELED;
			return -1;
		default:
			return 0;
	}
}

// ---- the interposed calls ----

// libpq_wait.c: the poll() of everything that is not a listed call.
int cairo_libpq_route(struct pollfd *fds, nfds_t nfds, int timeout, uintptr_t ra);

int poll(struct pollfd *fds, nfds_t nfds, int timeout)
{
	if (nb_listed()) {
		return nb_poll(fds, nfds, timeout);
	}
	return cairo_libpq_route(fds, nfds, timeout, (uintptr_t)__builtin_return_address(0));
}

int select(int nfds, fd_set *rd, fd_set *wr, fd_set *ex, struct timeval *tv)
{
	int ms = tv == NULL ? -1 : (int)(tv->tv_sec * 1000 + tv->tv_usec / 1000);
	if (!nb_listed() || nfds <= 0 || nfds > FD_SETSIZE) {
		struct timespec ts, *at = NULL;
		if (tv != NULL) {
			ts.tv_sec = tv->tv_sec;
			ts.tv_nsec = tv->tv_usec * 1000;
			at = &ts;
		}
		struct { const sigset_t *ss; size_t len; } no_mask = {NULL, (size_t)(_NSIG / 8)};
		return (int)syscall(SYS_pselect6, nfds, rd, wr, ex, at, &no_mask);
	}
	struct pollfd fds[FD_SETSIZE];
	nfds_t n = 0;
	for (int fd = 0; fd < nfds; fd++) {
		short ev = (short)((rd && FD_ISSET(fd, rd) ? POLLIN : 0) | (wr && FD_ISSET(fd, wr) ? POLLOUT : 0)
			| (ex && FD_ISSET(fd, ex) ? POLLPRI : 0));
		if (ev != 0) {
			fds[n].fd = fd;
			fds[n].events = ev;
			fds[n].revents = 0;
			n++;
		}
	}
	int r = nb_poll(fds, n, ms);
	if (r < 0) {
		return r;
	}
	if (rd) {
		FD_ZERO(rd);
	}
	if (wr) {
		FD_ZERO(wr);
	}
	if (ex) {
		FD_ZERO(ex);
	}
	int count = 0;
	for (nfds_t i = 0; i < n; i++) {
		short rv = fds[i].revents;
		if (rd && (rv & (POLLIN | POLLHUP | POLLERR))) {
			FD_SET(fds[i].fd, rd);
			count++;
		}
		if (wr && (rv & (POLLOUT | POLLERR))) {
			FD_SET(fds[i].fd, wr);
			count++;
		}
		if (ex && (rv & POLLPRI)) {
			FD_SET(fds[i].fd, ex);
			count++;
		}
	}
	return count;
}

int epoll_wait(int epfd, struct epoll_event *ev, int max, int timeout)
{
	if (!nb_listed()) {
		return real_epoll_pwait(epfd, ev, max, timeout);
	}
	int r = real_epoll_pwait(epfd, ev, max, 0);
	if (r != 0 || timeout == 0) {
		return r;
	}
	struct pollfd p = {.fd = epfd, .events = POLLIN};
	r = nb_poll(&p, 1, timeout);
	return r <= 0 ? r : real_epoll_pwait(epfd, ev, max, 0);
}

ssize_t recvfrom(int fd, void *buf, size_t len, int flags, struct sockaddr *addr, socklen_t *alen)
{
	if ((flags & MSG_DONTWAIT) || !nb_listed()) {
		return real_recvfrom(fd, buf, len, flags, addr, alen);
	}
	for (;;) {
		ssize_t r = real_recvfrom(fd, buf, len, flags | MSG_DONTWAIT, addr, alen);
		if (r >= 0 || (errno != EAGAIN && errno != EWOULDBLOCK)) {
			return r;
		}
		int w = nb_wait_fd(fd, POLLIN);
		if (w <= 0) {
			return w < 0 ? -1 : real_recvfrom(fd, buf, len, flags, addr, alen);
		}
	}
}

ssize_t recv(int fd, void *buf, size_t len, int flags)
{
	return recvfrom(fd, buf, len, flags, NULL, NULL);
}

ssize_t sendto(int fd, const void *buf, size_t len, int flags, const struct sockaddr *addr, socklen_t alen)
{
	if ((flags & MSG_DONTWAIT) || !nb_listed()) {
		return real_sendto(fd, buf, len, flags, addr, alen);
	}
	for (;;) {
		ssize_t r = real_sendto(fd, buf, len, flags | MSG_DONTWAIT, addr, alen);
		if (r >= 0 || (errno != EAGAIN && errno != EWOULDBLOCK)) {
			return r;
		}
		int w = nb_wait_fd(fd, POLLOUT);
		if (w <= 0) {
			return w < 0 ? -1 : real_sendto(fd, buf, len, flags, addr, alen);
		}
	}
}

ssize_t send(int fd, const void *buf, size_t len, int flags)
{
	return sendto(fd, buf, len, flags, NULL, 0);
}

ssize_t recvmsg(int fd, struct msghdr *msg, int flags)
{
	if ((flags & MSG_DONTWAIT) || !nb_listed()) {
		return real_recvmsg(fd, msg, flags);
	}
	for (;;) {
		ssize_t r = real_recvmsg(fd, msg, flags | MSG_DONTWAIT);
		if (r >= 0 || (errno != EAGAIN && errno != EWOULDBLOCK)) {
			return r;
		}
		int w = nb_wait_fd(fd, POLLIN);
		if (w <= 0) {
			return w < 0 ? -1 : real_recvmsg(fd, msg, flags);
		}
	}
}

ssize_t sendmsg(int fd, const struct msghdr *msg, int flags)
{
	if ((flags & MSG_DONTWAIT) || !nb_listed()) {
		return real_sendmsg(fd, msg, flags);
	}
	for (;;) {
		ssize_t r = real_sendmsg(fd, msg, flags | MSG_DONTWAIT);
		if (r >= 0 || (errno != EAGAIN && errno != EWOULDBLOCK)) {
			return r;
		}
		int w = nb_wait_fd(fd, POLLOUT);
		if (w <= 0) {
			return w < 0 ? -1 : real_sendmsg(fd, msg, flags);
		}
	}
}

// What the thread has seen each descriptor to be, so that reading a file
// costs no system call more: 0 not known, 1 a regular file or another that
// never waits, 2 one that can (a pipe, a socket, a FIFO, a terminal). close()
// and dup2() forget it. A stale entry can only make a call block as it
// would without Cairo, never read wrong data.
#define NB_FDS 4096
static __thread uint8_t nb_kind[NB_FDS];

static void nb_learn(int fd, mode_t mode);

static int nb_may_wait(int fd)
{
	if (fd < 0 || fd >= NB_FDS) {
		return 1;
	}
	if (nb_kind[fd] == 0) {
		struct stat st;
		int saved = errno;
		if (syscall(SYS_newfstatat, fd, "", &st, AT_EMPTY_PATH) != 0) {
			errno = saved;
			return 1;
		}
		errno = saved;
		nb_learn(fd, st.st_mode);
	}
	return nb_kind[fd] == 2;
}

static void nb_learn(int fd, mode_t mode)
{
	if (fd >= 0 && fd < NB_FDS) {
		nb_kind[fd] = S_ISREG(mode) || S_ISDIR(mode) || S_ISBLK(mode) ? 1 : 2;
	}
}

// PHP looks at each file it opens (fstat() in plain_wrapper.c): what it
// learns, the thread learns too, so a file costs no system call more.
int fstat(int fd, struct stat *st)
{
	int r = (int)syscall(SYS_newfstatat, fd, "", st, AT_EMPTY_PATH);
	if (r == 0) {
		nb_learn(fd, st->st_mode);
	}
	return r;
}

int close(int fd)
{
	if (fd >= 0 && fd < NB_FDS) {
		nb_kind[fd] = 0;
	}
	return (int)syscall(SYS_close, fd);
}

int dup2(int old, int fd)
{
	if (fd >= 0 && fd < NB_FDS) {
		nb_kind[fd] = 0;
	}
	if (old == fd) {
		return (int)syscall(SYS_fcntl, old, F_GETFD) < 0 ? -1 : fd;
	}
	return (int)syscall(SYS_dup3, old, fd, 0);
}

int dup3(int old, int fd, int flags)
{
	if (fd >= 0 && fd < NB_FDS) {
		nb_kind[fd] = 0;
	}
	return (int)syscall(SYS_dup3, old, fd, flags);
}

// read() and write() have no MSG_DONTWAIT: a look with poll() first, for a
// descriptor that can wait at all.
static int nb_ready_now(int fd, short events)
{
	if (!nb_may_wait(fd)) {
		return 1;
	}
	struct pollfd p = {.fd = fd, .events = events};
	return real_ppoll(&p, 1, 0) != 0;
}

ssize_t read(int fd, void *buf, size_t len)
{
	if (!nb_listed() || nb_ready_now(fd, POLLIN)) {
		return real_read(fd, buf, len);
	}
	int w = nb_wait_fd(fd, POLLIN);
	return w < 0 && errno != EAGAIN ? -1 : real_read(fd, buf, len);
}

ssize_t write(int fd, const void *buf, size_t len)
{
	if (!nb_listed() || nb_ready_now(fd, POLLOUT)) {
		return real_write(fd, buf, len);
	}
	int w = nb_wait_fd(fd, POLLOUT);
	return w < 0 && errno != EAGAIN ? -1 : real_write(fd, buf, len);
}

int connect(int fd, const struct sockaddr *addr, socklen_t len)
{
	if (!nb_listed()) {
		return real_connect(fd, addr, len);
	}
	int fl = (int)syscall(SYS_fcntl, fd, F_GETFL);
	if (fl < 0 || (fl & O_NONBLOCK)) {
		return real_connect(fd, addr, len);
	}
	syscall(SYS_fcntl, fd, F_SETFL, fl | O_NONBLOCK);
	int r = real_connect(fd, addr, len);
	if (r == 0 || errno != EINPROGRESS) {
		int saved = errno;
		syscall(SYS_fcntl, fd, F_SETFL, fl);
		errno = saved;
		return r;
	}
	int w = nb_park_one(fd, POLLOUT, -1);
	if (w == NB_DECLINED) {
		struct pollfd p = {.fd = fd, .events = POLLOUT};
		real_ppoll(&p, 1, -1);
	}
	syscall(SYS_fcntl, fd, F_SETFL, fl);
	if (w == NB_ENDED) {
		errno = ECANCELED;
		return -1;
	}
	int err = 0;
	socklen_t el = sizeof(err);
	if (getsockopt(fd, SOL_SOCKET, SO_ERROR, &err, &el) < 0) {
		return -1;
	}
	if (err != 0) {
		errno = err;
		return -1;
	}
	return 0;
}

int accept4(int fd, struct sockaddr *addr, socklen_t *len, int flags)
{
	if (!nb_listed()) {
		return real_accept4(fd, addr, len, flags);
	}
	for (;;) {
		if (nb_ready_now(fd, POLLIN)) {
			return real_accept4(fd, addr, len, flags);
		}
		int w = nb_wait_fd(fd, POLLIN);
		if (w <= 0) {
			return w < 0 ? -1 : real_accept4(fd, addr, len, flags);
		}
	}
}

int accept(int fd, struct sockaddr *addr, socklen_t *len)
{
	return accept4(fd, addr, len, 0);
}

// A child's exit: a pidfd becomes readable when the child has ended.
pid_t wait4(pid_t pid, int *status, int options, struct rusage *ru)
{
	if (pid <= 0 || (options & WNOHANG) || !nb_listed()) {
		return real_wait4(pid, status, options, ru);
	}
	pid_t r = real_wait4(pid, status, options | WNOHANG, ru);
	if (r != 0) {
		return r;
	}
	int pfd = (int)syscall(SYS_pidfd_open, pid, 0);
	if (pfd >= 0) {
		int w = nb_park_one(pfd, POLLIN, -1);
		close(pfd);
		if (w == NB_ENDED) {
			errno = ECANCELED;
			return -1;
		}
	}
	return real_wait4(pid, status, options, ru);
}

pid_t waitpid(pid_t pid, int *status, int options)
{
	return wait4(pid, status, options, NULL);
}

// A library's sleep (a retry, SQLite's busy wait): the fiber waits it out.
int nanosleep(const struct timespec *req, struct timespec *rem)
{
	if (!nb_listed() || req == NULL) {
		return real_nanosleep(req, rem);
	}
	int64_t ms = (int64_t)req->tv_sec * 1000 + (req->tv_nsec + 999999) / 1000000;
	int w = nb_park(NULL, 0, ms > INT_MAX ? INT_MAX : (int)ms);
	if (w == NB_DECLINED) {
		return real_nanosleep(req, rem);
	}
	if (rem != NULL) {
		rem->tv_sec = 0;
		rem->tv_nsec = 0;
	}
	if (w == NB_ENDED) {
		errno = EINTR;
		return -1;
	}
	return 0;
}

int usleep(useconds_t us)
{
	struct timespec ts = {.tv_sec = us / 1000000, .tv_nsec = (long)(us % 1000000) * 1000};
	return nanosleep(&ts, NULL);
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_nonblocking, 0, 0, 1)
	ZEND_ARG_INFO(0, names)
ZEND_END_ARG_INFO()

static const zend_function_entry nb_functions[] = {
	PHP_FE(cairo_nonblocking, arginfo_cairo_nonblocking)
	PHP_FE_END
};

// The request's memory goes with it: Hooks::waitFds is looked up again,
// and what the thread calls from here on (its shutdown) is never listed.
static void nb_request_end(void)
{
	wait_fds_fn = NULL;
	nb_count = 0;
}

const cairo_extension cairo_nonblock = {
	.request_end = nb_request_end,
	.functions = nb_functions,
};
