// libc's waiting calls, defined by the binary: the ones on files, pipes and
// any descriptor, sleeps and a child's exit. nonblock_sockets.c has the
// sockets' own.
//
// The dynamic linker binds every library's calls to the executable first
// (as for libpq_wait.c's poll), and a static binary has no other
// definition. A call that is not a listed extension's (nonblock.c) is the
// system call and nothing more. A listed one moves its wait to the fiber
// and changes nothing else: what it returns, when its socket's own
// timeout ends it, and how much of a buffer it sends or fills are the
// kernel's for a call that blocks. Go makes no libc calls for its own I/O.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <stdarg.h>
#include <stdint.h>
#include <string.h>
#include <sys/epoll.h>
#include <sys/file.h>
#include <sys/select.h>
#include <sys/stat.h>
#include <sys/wait.h>

#include <php.h>

#include "_cgo_export.h"
#include "fiber_session.h"
#include "hooks.h"
#include "nonblock_fd.h"
#include "own.h"

#ifndef RWF_NOWAIT
#define RWF_NOWAIT 0x00000008
#endif

#define real_readv(fd, v, n) ((ssize_t)syscall(SYS_readv, fd, v, n))
#define real_writev(fd, v, n) ((ssize_t)syscall(SYS_writev, fd, v, n))
#define real_wait4(p, s, o, r) ((pid_t)syscall(SYS_wait4, p, s, o, r))

// ---- what a descriptor is ----

// What the thread has seen each descriptor to be, so that reading a file
// costs no system call more. close() and dup2() forget it. A stale entry
// can only make a call block as it would without Cairo, never read wrong
// data.
#define NB_FDS 4096
static __thread uint8_t nb_kind[NB_FDS];
static __thread uint8_t nb_owner[NB_FDS];   // the entry that connected it, plus 1; 0: none
#define NB_PAIRED UINT8_MAX                  // no entry's: an end of a socket pair

#ifndef SYS_newfstatat
#define SYS_newfstatat SYS_fstatat   // its name on some architectures
#endif

static uint8_t kind_from(int fd, mode_t mode)
{
	return S_ISREG(mode) || S_ISDIR(mode) || S_ISBLK(mode) ? K_FILE   // never waits
		: S_ISFIFO(mode) ? K_PIPE
		: S_ISSOCK(mode) ? K_SOCKET
		: S_ISCHR(mode) && isatty(fd) ? K_TERMINAL
		: K_OTHER;   // another device
}

int nb_kind_of(int fd)
{
	if (fd >= 0 && fd < NB_FDS && nb_kind[fd] != K_UNKNOWN) {
		return nb_kind[fd];
	}
	struct stat st;
	int saved = errno;
	int kind = syscall(SYS_newfstatat, fd, "", &st, AT_EMPTY_PATH) == 0 ? kind_from(fd, st.st_mode) : K_OTHER;
	errno = saved;
	if (fd >= 0 && fd < NB_FDS) {
		nb_kind[fd] = (uint8_t)kind;
	}
	return kind;
}

static void forget(int fd)
{
	if (fd >= 0 && fd < NB_FDS) {
		nb_kind[fd] = K_UNKNOWN;
		nb_owner[fd] = 0;
	}
}

void nb_connected(int fd, int entry)
{
	if (fd >= 0 && fd < NB_FDS && entry >= 0 && entry < NB_PAIRED - 1) {
		nb_owner[fd] = (uint8_t)(entry + 1);
	}
}

void nb_paired(int fd)
{
	if (fd >= 0 && fd < NB_FDS) {
		nb_owner[fd] = NB_PAIRED;
	}
}

int nb_owner_flags(int fd, int fl)
{
	if (fd < 0 || fd >= NB_FDS || nb_owner[fd] == 0) {
		return 0;
	}
	if (nb_owner[fd] == NB_PAIRED) {
		return fl;
	}
	int owners = nb_flags_of(nb_owner[fd] - 1);
	return (owners & NB_CONCURRENT) ? owners : 0;
}

// read() and write(): a stream function waits for pipes, for a terminal
// (somebody types there), for a socket that a listed extension connected and
// for an end of a socket pair.
static int flags_on(int fd, int kind, int fl)
{
	return kind != K_PIPE && kind != K_TERMINAL && (fl & NB_PIPES) ? nb_owner_flags(fd, fl) : fl;
}

// PHP looks at each file it opens (fstat() in plain_wrapper.c): what it
// learns, the thread learns too.
int fstat(int fd, struct stat *st)
{
	int r = (int)syscall(SYS_newfstatat, fd, "", st, AT_EMPTY_PATH);
	if (r == 0 && fd >= 0 && fd < NB_FDS) {
		int saved = errno;   // isatty() says no with an error
		nb_kind[fd] = kind_from(fd, st->st_mode);
		errno = saved;
	}
	return r;
}

int close(int fd)
{
	forget(fd);
	// The descriptor is closed before another fiber runs: one that closes
	// it too meanwhile would have this call close the next with its number.
	long wait = cairo_sockets_waited() ? nb_closing(fd) : 0;
	int r = (int)syscall(SYS_close, fd);
	if (wait != 0) {
		nb_closed(wait);
	}
	return r;
}

int dup2(int old, int fd)
{
	forget(fd);
	if (old == fd) {
		return (int)syscall(SYS_fcntl, old, F_GETFD) < 0 ? -1 : fd;
	}
	return (int)syscall(SYS_dup3, old, fd, 0);
}

int dup3(int old, int fd, int flags)
{
	forget(fd);
	return (int)syscall(SYS_dup3, old, fd, flags);
}

// ---- waiting for one descriptor ----

static int64_t now_ms(void)
{
	return cairo_mono_ns() / 1000000;
}

int nb_socket_timeout(int fd, int option)
{
	struct timeval tv;
	socklen_t len = sizeof(tv);
	int saved = errno;
	int ms = -1;
	if (syscall(SYS_getsockopt, fd, SOL_SOCKET, option, &tv, &len) == 0 && (tv.tv_sec != 0 || tv.tv_usec != 0)) {
		int64_t t = (int64_t)tv.tv_sec * 1000 + (tv.tv_usec + 999) / 1000;
		ms = t > INT_MAX ? INT_MAX : (int)t;
	}
	errno = saved;
	return ms;
}

int nb_wait_fd(int fd, short events, int option, int flags)
{
	int fl = (int)syscall(SYS_fcntl, fd, F_GETFL);
	if (fl >= 0 && (fl & O_NONBLOCK)) {
		errno = EAGAIN;
		return -1;
	}
	struct pollfd p = {.fd = fd, .events = events};
	switch (nb_park(&p, 1, option != 0 ? nb_socket_timeout(fd, option) : -1, flags)) {
		case NB_READY:
			return 1;
		case NB_TIMEOUT:
			errno = EAGAIN;
			return -1;
		case NB_ENDED:
			errno = ECANCELED;
			return -1;
		default:
			return 0;
	}
}

int nb_ready_now(int fd, short events)
{
	struct pollfd p = {.fd = fd, .events = events};
	return real_ppoll(&p, 1, 0) != 0;
}

// For a pipe or a device, which take no MSG_DONTWAIT: a look first, then
// the wait. Returns as nb_wait_fd() does, and 1 when it is ready already.
static int wait_first(int fd, short events, int flags)
{
	return nb_ready_now(fd, events) ? 1 : nb_wait_fd(fd, events, 0, flags);
}

// ---- poll, select, epoll ----

// poll() for a listed call: ready descriptors at once, else the fiber
// parks until one is or the time is up.
static int nb_poll(struct pollfd *fds, nfds_t n, int ms, int flags)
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
		switch (nb_park(fds, n, left, flags)) {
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

// libpq_wait.c: the poll() of everything that is not a listed call.
int cairo_libpq_route(struct pollfd *fds, nfds_t nfds, int timeout, uintptr_t ra);

int poll(struct pollfd *fds, nfds_t nfds, int timeout)
{
	int fl = nfds == 1 ? listed_on(fds[0].fd) : listed_all();
	if (fl != 0) {
		return nb_poll(fds, nfds, timeout, fl);
	}
	return cairo_libpq_route(fds, nfds, timeout, (uintptr_t)__builtin_return_address(0));
}

static int timespec_ms(const struct timespec *ts)
{
	if (ts == NULL) {
		return -1;
	}
	int64_t ms = (int64_t)ts->tv_sec * 1000 + (ts->tv_nsec + 999999) / 1000000;
	return ms > INT_MAX ? INT_MAX : (int)ms;
}

// The system call, made again where a signal of Go's ended it (nb_again());
// with a mask the caller waits for a signal of its own.
static int ppoll_out(struct pollfd *fds, nfds_t nfds, const struct timespec *timeout, const sigset_t *mask)
{
	struct timespec ts, *at = NULL;
	if (timeout != NULL) {
		ts = *timeout;   // the system call counts it down
		at = &ts;
	}
	for (;;) {
		sig_atomic_t signals = nb_script_signals;
		int r = (int)syscall(SYS_ppoll, fds, nfds, at, mask, (size_t)(_NSIG / 8));
		if (r >= 0 || mask != NULL || !nb_again(signals)) {
			return r;
		}
	}
}

int ppoll(struct pollfd *fds, nfds_t nfds, const struct timespec *timeout, const sigset_t *mask)
{
	int fl = mask == NULL ? listed_all() : 0;
	if (fl != 0) {
		return nb_poll(fds, nfds, timespec_ms(timeout), fl);
	}
	return NB_WATCHED("ppoll", ppoll_out(fds, nfds, timeout, mask));
}

static int real_pselect(int nfds, fd_set *rd, fd_set *wr, fd_set *ex, const struct timespec *timeout, const sigset_t *mask)
{
	struct timespec ts, *at = NULL;
	if (timeout != NULL) {
		ts = *timeout;
		at = &ts;
	}
	struct { const sigset_t *ss; size_t len; } with_mask = {mask, (size_t)(_NSIG / 8)};
	// The system call counts ts down and leaves the sets alone when it
	// fails, so the wait can be made again (nb_again()); with a mask the
	// caller waits for a signal of its own.
	for (;;) {
		sig_atomic_t signals = nb_script_signals;
		int r = (int)syscall(SYS_pselect6, nfds, rd, wr, ex, at, &with_mask);
		if (r >= 0 || mask != NULL || !nb_again(signals)) {
			return r;
		}
	}
}

// select() for a listed call, through poll().
static int nb_select(int nfds, fd_set *rd, fd_set *wr, fd_set *ex, int ms, int flags)
{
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
	int r = nb_poll(fds, n, ms, flags);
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

int pselect(int nfds, fd_set *rd, fd_set *wr, fd_set *ex, const struct timespec *timeout, const sigset_t *mask)
{
	int fl = mask == NULL && nfds > 0 && nfds <= FD_SETSIZE ? listed_all() : 0;
	if (fl != 0) {
		return nb_select(nfds, rd, wr, ex, timespec_ms(timeout), fl);
	}
	return NB_WATCHED("pselect", real_pselect(nfds, rd, wr, ex, timeout, mask));
}

int select(int nfds, fd_set *rd, fd_set *wr, fd_set *ex, struct timeval *tv)
{
	struct timespec ts, *at = NULL;
	if (tv != NULL) {
		ts.tv_sec = tv->tv_sec;
		ts.tv_nsec = tv->tv_usec * 1000;
		at = &ts;
	}
	return pselect(nfds, rd, wr, ex, at, NULL);
}

// The system call, made again for the time that is left where a signal of
// Go's ended it (nb_again()); with a mask the caller waits for a signal of
// its own.
static int real_epoll_pwait(int epfd, struct epoll_event *ev, int max, int timeout, const sigset_t *mask)
{
	int64_t until = cairo_mono_ns() + (int64_t)timeout * 1000000;
	for (;;) {
		sig_atomic_t signals = nb_script_signals;
		int r = (int)syscall(SYS_epoll_pwait, epfd, ev, max, timeout, mask, (size_t)(_NSIG / 8));
		if (r >= 0 || mask != NULL || !nb_again(signals)) {
			return r;
		}
		timeout = nb_ms_left(timeout, until);
	}
}

// A library that waits in an epoll of its own.
int epoll_pwait(int epfd, struct epoll_event *ev, int max, int timeout, const sigset_t *mask)
{
	int fl = mask == NULL ? listed_all() : 0;
	if (fl == 0) {
		return NB_WATCHED("epoll_wait", real_epoll_pwait(epfd, ev, max, timeout, mask));
	}
	int r = (int)syscall(SYS_epoll_pwait, epfd, ev, max, 0, NULL, (size_t)(_NSIG / 8));
	if (r != 0 || timeout == 0) {
		return r;
	}
	// An epoll is itself readable once it has an event.
	struct pollfd p = {.fd = epfd, .events = POLLIN};
	r = nb_poll(&p, 1, timeout, fl);
	return r <= 0 ? r : (int)syscall(SYS_epoll_pwait, epfd, ev, max, 0, NULL, (size_t)(_NSIG / 8));
}

int epoll_wait(int epfd, struct epoll_event *ev, int max, int timeout)
{
	return epoll_pwait(epfd, ev, max, timeout, NULL);
}

// musl has all of epoll in one object, and a static binary that calls
// epoll_ctl() (Cairo's own epoll does) would get that object's two waits
// beside the two above. With the rest of the object defined here, musl's
// is never linked.
#ifndef __GLIBC__
int epoll_create1(int flags)
{
	return (int)syscall(SYS_epoll_create1, flags);
}

int epoll_create(int size)
{
	if (size <= 0) {
		errno = EINVAL;
		return -1;
	}
	return epoll_create1(0);
}

int epoll_ctl(int epfd, int op, int fd, struct epoll_event *ev)
{
	return (int)syscall(SYS_epoll_ctl, epfd, op, fd, ev);
}
#endif

// ---- read and write ----

ssize_t read(int fd, void *buf, size_t len)
{
	int fl = nb_listed();
	if (fl == 0) {
		return NB_WATCHED("read", real_read(fd, buf, len));
	}
	int kind = nb_kind_of(fd);
	fl = flags_on(fd, kind, fl);
	if (kind == K_FILE || fl == 0) {
		return NB_WATCHED("read", real_read(fd, buf, len));
	}
	if (kind == K_SOCKET) {
		return nb_recv(fd, buf, len, 0, NULL, fl);
	}
	return wait_first(fd, POLLIN, fl) < 0 ? -1 : real_read(fd, buf, len);
}

// A message over a caller's list of buffers.
static struct msghdr over(const struct iovec *iov, int n)
{
	// unsafe: a msghdr has no const for its list of buffers, which
	// nb_recvmsg() and nb_sendmsg() read and never write.
	return (struct msghdr){.msg_iov = unsafe_not_const(iov), .msg_iovlen = (size_t)n};
}

ssize_t readv(int fd, const struct iovec *iov, int n)
{
	int fl = nb_listed();
	if (fl == 0) {
		return NB_WATCHED("readv", real_readv(fd, iov, n));
	}
	int kind = nb_kind_of(fd);
	fl = flags_on(fd, kind, fl);
	if (kind == K_FILE || fl == 0) {
		return NB_WATCHED("readv", real_readv(fd, iov, n));
	}
	if (kind == K_SOCKET) {
		struct msghdr m = over(iov, n);
		return nb_recvmsg(fd, &m, 0, fl);
	}
	return wait_first(fd, POLLIN, fl) < 0 ? -1 : real_readv(fd, iov, n);
}

// One try at a pipe that would otherwise block: what fits without waiting
// (pwritev2 with RWF_NOWAIT; all of it or nothing up to PIPE_BUF, as the
// kernel promises). Linux before 6.4 has no such write for a pipe: there a
// pipe that poll() calls writable takes PIPE_BUF bytes without waiting, so
// that much is written. -1 with EAGAIN: the pipe is full.
static ssize_t pipe_write_some(int fd, const void *buf, size_t len)
{
	static int nowait = 1;   // 0 once the kernel refused it: the same for every thread
	if (__atomic_load_n(&nowait, __ATOMIC_RELAXED)) {
		// unsafe: an iovec has no const for the bytes of a write, which the
		// kernel reads.
		struct iovec v = {.iov_base = unsafe_not_const(buf), .iov_len = len};
		ssize_t r = (ssize_t)syscall(SYS_pwritev2, fd, &v, 1, -1L, 0L, RWF_NOWAIT);
		if (r >= 0 || (errno != EOPNOTSUPP && errno != ENOSYS && errno != EINVAL)) {
			return r;
		}
		__atomic_store_n(&nowait, 0, __ATOMIC_RELAXED);
	}
	if (!nb_ready_now(fd, POLLOUT)) {
		errno = EAGAIN;
		return -1;
	}
	return real_write(fd, buf, len < PIPE_BUF ? len : PIPE_BUF);
}

// write() on a pipe that blocks returns once all of it is written: so does
// this, and the fiber waits while the pipe is full.
static ssize_t nb_pipe_write(int fd, const void *buf, size_t len, int fl)
{
	size_t sent = 0;
	while (sent < len) {
		ssize_t r = pipe_write_some(fd, (const char *)buf + sent, len - sent);
		if (r >= 0) {
			sent += (size_t)r;
			continue;
		}
		if (errno != EAGAIN) {
			break;
		}
		int w = nb_wait_fd(fd, POLLOUT, 0, fl);
		if (w < 0) {
			break;
		}
		if (w == 0) {
			r = real_write(fd, (const char *)buf + sent, len - sent);
			if (r > 0) {
				sent += (size_t)r;
			}
			break;
		}
	}
	return sent > 0 || len == 0 ? (ssize_t)sent : -1;
}

ssize_t write(int fd, const void *buf, size_t len)
{
	int fl = nb_listed();
	if (fl == 0) {
		return NB_WATCHED("write", real_write(fd, buf, len));
	}
	int kind = nb_kind_of(fd);
	fl = flags_on(fd, kind, fl);
	if (kind == K_FILE || fl == 0) {
		return NB_WATCHED("write", real_write(fd, buf, len));
	}
	if (kind == K_SOCKET) {
		return nb_send(fd, buf, len, 0, NULL, fl);
	}
	if (kind == K_PIPE) {
		return nb_pipe_write(fd, buf, len, fl);
	}
	return wait_first(fd, POLLOUT, fl) < 0 ? -1 : real_write(fd, buf, len);
}

ssize_t writev(int fd, const struct iovec *iov, int n)
{
	int fl = nb_listed();
	if (fl == 0) {
		return NB_WATCHED("writev", real_writev(fd, iov, n));
	}
	int kind = nb_kind_of(fd);
	fl = flags_on(fd, kind, fl);
	if (kind == K_FILE || fl == 0) {
		return NB_WATCHED("writev", real_writev(fd, iov, n));
	}
	if (kind == K_SOCKET) {
		struct msghdr m = over(iov, n);
		return nb_sendmsg(fd, &m, 0, fl);
	}
	// Several buffers to a pipe: the wait for room is the fiber's, the rest
	// of a large one the thread's.
	return wait_first(fd, POLLOUT, fl) < 0 ? -1 : real_writev(fd, iov, n);
}

// ---- from one descriptor to another ----

// What PHP's copies ask the kernel for from PHP 8.6 on (copy(),
// stream_copy_to_stream()). The kernel waits in the middle of such a call
// for a side that is not ready, so a pipe or a terminal is waited for
// before it, and a call then moves what is there or has room and returns.
// A socket of PHP's streams (a pair's) is refused as the kernel refuses
// what it cannot do this way: PHP then copies with read() and write().
// 1: the call can be made; -1: errno is set.
static int copy_first(int in, int out, int fl)
{
	int from = nb_kind_of(in), to = nb_kind_of(out);
	int in_fl = flags_on(in, from, fl), out_fl = flags_on(out, to, fl);
	if ((fl & NB_PIPES) && ((from == K_SOCKET && in_fl != 0) || (to == K_SOCKET && out_fl != 0))) {
		errno = EINVAL;
		return -1;
	}
	if (from != K_FILE && in_fl != 0 && wait_first(in, POLLIN, in_fl) < 0) {
		return -1;
	}
	return to != K_FILE && out_fl != 0 && wait_first(out, POLLOUT, out_fl) < 0 ? -1 : 1;
}

ssize_t splice(int in, off_t *in_at, int out, off_t *out_at, size_t len, unsigned flags)
{
	int fl = flags & SPLICE_F_NONBLOCK ? 0 : nb_listed();
	if (fl == 0) {
		return NB_WATCHED("splice", (ssize_t)syscall(SYS_splice, in, in_at, out, out_at, len, flags));
	}
	return copy_first(in, out, fl) < 0 ? -1 : (ssize_t)syscall(SYS_splice, in, in_at, out, out_at, len, flags);
}

// The most that one call moves, whatever it is asked for (MAX_RW_COUNT).
#define COPY_MOST ((size_t)0x7ffff000)

// PHP 8.6.1 asks for as much as the type holds until the file ends. From
// its second call on the file's position and that length pass what a
// position can be, which the kernel refuses (EINVAL), and PHP takes the copy
// for done: a pipe got the first 64 KiB of a file. So no call asks for more
// than one moves.
ssize_t sendfile(int out, int in, off_t *in_at, size_t len)
{
	size_t most = len < COPY_MOST ? len : COPY_MOST;
	int fl = nb_listed();
	if (fl == 0) {
		return NB_WATCHED("sendfile", (ssize_t)syscall(SYS_sendfile, out, in, in_at, most));
	}
	return copy_first(in, out, fl) < 0 ? -1 : (ssize_t)syscall(SYS_sendfile, out, in, in_at, most);
}

// ---- a child's exit, sleeps ----

// A pidfd becomes readable when the child has ended.
pid_t wait4(pid_t pid, int *status, int options, struct rusage *ru)
{
	int fl = pid > 0 && !(options & WNOHANG) ? nb_listed() : 0;
	if (fl == 0) {
		return NB_WATCHED("waitpid", real_wait4(pid, status, options, ru));
	}
	pid_t r = real_wait4(pid, status, options | WNOHANG, ru);
	if (r != 0) {
		return r;
	}
	int pfd = (int)syscall(SYS_pidfd_open, pid, 0);
	if (pfd >= 0) {
		struct pollfd p = {.fd = pfd, .events = POLLIN};
		if (nb_park(&p, 1, -1, NB_RAW) == NB_ENDED) {
			// The fiber's context ended, and whoever waited has given the
			// child up (proc_close(), pclose()): Go waits for it on the
			// pidfd, which it takes, or the child would stay in the
			// process table for as long as the server runs.
			goReapChild(pfd, pid);
			errno = ECANCELED;
			return -1;
		}
		close(pfd);
	}
	return real_wait4(pid, status, options, ru);
}

pid_t waitpid(pid_t pid, int *status, int options)
{
	return wait4(pid, status, options, NULL);
}

// A sleep of the thread, made again for the time that is left where a
// signal of Go's ended it (nb_again()).
static int sleep_out(clockid_t clock, int flags, const struct timespec *req, struct timespec *rem)
{
	if (req == NULL) {
		return (int)syscall(SYS_clock_nanosleep, clock, flags, req, rem);
	}
	struct timespec left = *req, more = left;
	for (;;) {
		sig_atomic_t signals = nb_script_signals;
		int r = (int)syscall(SYS_clock_nanosleep, clock, flags, &left, &more);
		if (r == 0 || !nb_again(signals)) {
			if (r != 0 && errno == EINTR && rem != NULL && !(flags & TIMER_ABSTIME)) {
				*rem = more;
			}
			return r;
		}
		if (!(flags & TIMER_ABSTIME)) {
			left = more;
		}
	}
}

// A library's sleep (a retry, SQLite's busy wait): the fiber waits it out.
int nanosleep(const struct timespec *req, struct timespec *rem)
{
	int flags = req == NULL ? 0 : nb_listed_sleep();
	if (flags == 0) {
		return NB_WATCHED("sleep", sleep_out(CLOCK_MONOTONIC, 0, req, rem));
	}
	// SQLite is told by no return value that nobody waits for its lock any
	// more (the context ended). It counts the time that it asked to sleep,
	// so with sleeps that take none it is at its limit, and out, at once.
	int w = (flags & NB_SLEEPS) && EG(exception) != NULL ? NB_ENDED : nb_park(NULL, 0, timespec_ms(req), NB_RAW);
	if (w == NB_DECLINED) {
		return sleep_out(CLOCK_MONOTONIC, 0, req, rem);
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

unsigned int sleep(unsigned int seconds)
{
	struct timespec ts = {.tv_sec = seconds}, rem = {0};
	return nanosleep(&ts, &rem) == 0 ? 0 : (unsigned int)rem.tv_sec;
}

// Returns the error itself and leaves errno alone, unlike the others.
int clock_nanosleep(clockid_t clock, int flags, const struct timespec *req, struct timespec *rem)
{
	int saved = errno;
	int r = flags == 0 && (clock == CLOCK_REALTIME || clock == CLOCK_MONOTONIC)
		? nanosleep(req, rem)
		: sleep_out(clock, flags, req, rem);
	int err = r == 0 ? 0 : errno;
	errno = saved;
	return err;
}

// ---- waits with no descriptor: Go makes the call ----

// What Go answered for a call it made, or the call itself where the fiber
// cannot wait.
static int handed_off(int call, int fd, int arg, long nr)
{
	int r = nb_handoff(call, fd, arg);
	return r != NB_NOT_MADE ? r : (int)syscall(nr, fd, arg);
}

int fsync(int fd)
{
	if (nb_listed() == 0) {
		return NB_WATCHED("fsync", (int)syscall(SYS_fsync, fd));
	}
	return handed_off(NB_FSYNC, fd, 0, SYS_fsync);
}

int fdatasync(int fd)
{
	if (nb_listed() == 0) {
		return NB_WATCHED("fdatasync", (int)syscall(SYS_fdatasync, fd));
	}
	return handed_off(NB_FDATASYNC, fd, 0, SYS_fdatasync);
}

// ---- locks ----

// A lock that is held is asked for again from the fiber, without waiting,
// until it is free: at once, then after 1 ms, 2, 4, 8, and every 16 ms from
// then on. Waits out the time before the next try and says what nb_park()
// did; *ms is the time after that one.
static int lock_pause(int *ms)
{
	int w = nb_park(NULL, 0, *ms, NB_RAW);
	*ms = *ms < 16 ? *ms * 2 : 16;
	return w;
}

// The kernel has no way to end a wait for a lock, so nothing waits in it: a
// thread of Go's that did would be held, with a duplicate of the
// descriptor, until the lock is free, long after its request, and there is
// one for each waiting fiber. The fiber asks again instead (lock_pause()).
int flock(int fd, int op)
{
	int fl = (op & LOCK_NB) || (op & ~LOCK_NB) == LOCK_UN ? 0 : nb_listed_sleep();
	if (fl == 0) {
		return NB_WATCHED("flock", (int)syscall(SYS_flock, fd, op));
	}
	for (int ms = 1;;) {
		int r = (int)syscall(SYS_flock, fd, op | LOCK_NB);
		if (r == 0 || errno != EWOULDBLOCK) {
			return r;
		}
		int w = lock_pause(&ms);
		if (w == NB_DECLINED) {
			return (int)syscall(SYS_flock, fd, op);
		}
		if (w == NB_ENDED) {
			cairo_fiber_session_unlocked(fd);
			errno = ECANCELED;
			return -1;
		}
	}
}

// A lock of fcntl() that waits (F_SETLKW, F_OFD_SETLKW) is asked for again
// in the same way, and could not be Go's to wait for in any case: a lock of
// the process is dropped when any descriptor of its file is closed, a
// duplicate too, and a wait that was given up cannot hand back what came
// later without dropping a lock the process had there before. The kernel
// looks for no deadlock on that path, so two processes that wait for each
// other end at the request's deadline instead of with EDEADLK.
static int lock_on_fiber(int fd, int cmd, struct flock *lk)
{
	int asking = cmd == F_SETLKW ? F_SETLK : F_OFD_SETLK;
	for (int ms = 1;;) {
		int r = (int)syscall(SYS_fcntl, fd, asking, lk);
		if (r == 0 || (errno != EAGAIN && errno != EACCES)) {
			return r;
		}
		int w = lock_pause(&ms);
		if (w == NB_DECLINED) {
			return (int)syscall(SYS_fcntl, fd, cmd, lk);
		}
		if (w == NB_ENDED) {
			errno = ECANCELED;
			return -1;
		}
	}
}

// Every command but the waiting locks is the system call. libc's own
// fcntl() does one thing more, which is kept: F_GETOWN asks with
// F_GETOWN_EX, because the id of a process group is negative and the plain
// call's answer would read as an error.
int fcntl(int fd, int cmd, ...)
{
	va_list ap;
	va_start(ap, cmd);
	void *arg = va_arg(ap, void *);
	va_end(ap);
	if (cmd == F_SETLKW || cmd == F_OFD_SETLKW) {
		if (arg == NULL || nb_listed() == 0) {
			return NB_WATCHED("fcntl", (int)syscall(SYS_fcntl, fd, cmd, arg));
		}
		return lock_on_fiber(fd, cmd, arg);
	}
	if (cmd == F_GETOWN) {
		struct f_owner_ex owner;
		if (syscall(SYS_fcntl, fd, F_GETOWN_EX, &owner) < 0) {
			return -1;
		}
		return owner.type == F_OWNER_PGRP ? -owner.pid : owner.pid;
	}
	return (int)syscall(SYS_fcntl, fd, cmd, arg);
}

#ifdef __GLIBC__
// What glibc's headers make of fcntl() for a program built with 64-bit
// file offsets.
int fcntl64(int fd, int cmd, ...) __attribute__((alias("fcntl")));

// glibc's lockf() does not come through fcntl() above (musl's does): this
// is it, as glibc has it.
int lockf(int fd, int cmd, off_t len)
{
	struct flock lk = {.l_type = F_WRLCK, .l_whence = SEEK_CUR, .l_len = len};
	switch (cmd) {
	case F_TEST:
		lk.l_type = F_RDLCK;
		if (fcntl(fd, F_GETLK, &lk) < 0) {
			return -1;
		}
		if (lk.l_type == F_UNLCK || lk.l_pid == getpid()) {
			return 0;
		}
		errno = EACCES;
		return -1;
	case F_ULOCK:
		lk.l_type = F_UNLCK;
		return fcntl(fd, F_SETLK, &lk);
	case F_LOCK:
		return fcntl(fd, F_SETLKW, &lk);
	case F_TLOCK:
		return fcntl(fd, F_SETLK, &lk);
	}
	errno = EINVAL;
	return -1;
}

int lockf64(int fd, int cmd, off_t len) __attribute__((alias("lockf")));
#endif

// ---- the hardened forms that glibc's headers turn the calls into ----

#ifdef __GLIBC__
extern void __chk_fail(void) __attribute__((noreturn));

int __poll_chk(struct pollfd *fds, nfds_t nfds, int timeout, size_t size)
{
	if (size / sizeof(*fds) < nfds) {
		__chk_fail();
	}
	return poll(fds, nfds, timeout);
}

int __ppoll_chk(struct pollfd *fds, nfds_t nfds, const struct timespec *timeout, const sigset_t *mask, size_t size)
{
	if (size / sizeof(*fds) < nfds) {
		__chk_fail();
	}
	return ppoll(fds, nfds, timeout, mask);
}

ssize_t __read_chk(int fd, void *buf, size_t len, size_t size)
{
	if (len > size) {
		__chk_fail();
	}
	return read(fd, buf, len);
}
#endif
