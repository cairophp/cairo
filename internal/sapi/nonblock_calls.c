// PROTOTYPE: libc's waiting calls, defined by the binary.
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
#include <poll.h>
#include <signal.h>
#include <stdint.h>
#include <string.h>
#include <sys/epoll.h>
#include <sys/file.h>
#include <sys/select.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <sys/uio.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

#include <php.h>

#include "hooks.h"
#include "nonblock.h"

#ifndef RWF_NOWAIT
#define RWF_NOWAIT 0x00000008
#endif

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
#define real_readv(fd, v, n) ((ssize_t)syscall(SYS_readv, fd, v, n))
#define real_writev(fd, v, n) ((ssize_t)syscall(SYS_writev, fd, v, n))
#define real_connect(fd, a, l) ((int)syscall(SYS_connect, fd, a, l))
#define real_accept4(fd, a, l, f) ((int)syscall(SYS_accept4, fd, a, l, f))
#define real_wait4(p, s, o, r) ((pid_t)syscall(SYS_wait4, p, s, o, r))
#define real_nanosleep(req, rem) ((int)syscall(SYS_nanosleep, req, rem))

// A listed entry that covers every call, not only pipes, locks and syncs.
static inline int listed_all(void)
{
	int fl = nb_listed();
	return (fl & NB_PIPES) ? 0 : fl;
}

// ---- what a descriptor is ----

// What the thread has seen each descriptor to be, so that reading a file
// costs no system call more. close() and dup2() forget it. A stale entry
// can only make a call block as it would without Cairo, never read wrong
// data.
enum { K_UNKNOWN, K_FILE, K_PIPE, K_SOCKET, K_OTHER };
#define NB_FDS 4096
static __thread uint8_t nb_kind[NB_FDS];

static uint8_t kind_from(mode_t mode)
{
	return S_ISREG(mode) || S_ISDIR(mode) || S_ISBLK(mode) ? K_FILE   // never waits
		: S_ISFIFO(mode) ? K_PIPE
		: S_ISSOCK(mode) ? K_SOCKET
		: K_OTHER;   // a terminal, a device
}

static int kind_of(int fd)
{
	if (fd >= 0 && fd < NB_FDS && nb_kind[fd] != K_UNKNOWN) {
		return nb_kind[fd];
	}
	struct stat st;
	int saved = errno;
	int kind = syscall(SYS_newfstatat, fd, "", &st, AT_EMPTY_PATH) == 0 ? kind_from(st.st_mode) : K_OTHER;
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
	}
}

// PHP looks at each file it opens (fstat() in plain_wrapper.c): what it
// learns, the thread learns too.
int fstat(int fd, struct stat *st)
{
	int r = (int)syscall(SYS_newfstatat, fd, "", st, AT_EMPTY_PATH);
	if (r == 0 && fd >= 0 && fd < NB_FDS) {
		nb_kind[fd] = kind_from(st->st_mode);
	}
	return r;
}

int close(int fd)
{
	forget(fd);
	return (int)syscall(SYS_close, fd);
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

// A socket's own timeout (SO_RCVTIMEO, SO_SNDTIMEO) in milliseconds; -1:
// none, or not a socket.
static int socket_timeout(int fd, int option)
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

// The call on fd would block: waits as the kernel would for it, for the
// socket's own timeout at most (option: SO_RCVTIMEO or SO_SNDTIMEO, 0 for
// none). Returns 1 to make the call again, 0 to make it as it is (the
// fiber cannot wait here), -1 to fail it with errno: EAGAIN for a
// descriptor that does not block and at the timeout, ECANCELED when the
// context ended.
static int wait_fd(int fd, short events, int option, int flags)
{
	int fl = (int)syscall(SYS_fcntl, fd, F_GETFL);
	if (fl >= 0 && (fl & O_NONBLOCK)) {
		errno = EAGAIN;
		return -1;
	}
	struct pollfd p = {.fd = fd, .events = events};
	switch (nb_park(&p, 1, option != 0 ? socket_timeout(fd, option) : -1, flags)) {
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

static int ready_now(int fd, short events)
{
	struct pollfd p = {.fd = fd, .events = events};
	return real_ppoll(&p, 1, 0) != 0;
}

// For a pipe or a device, which take no MSG_DONTWAIT: a look first, then
// the wait. Returns as wait_fd() does, and 1 when it is ready already.
static int wait_first(int fd, short events, int flags)
{
	return ready_now(fd, events) ? 1 : wait_fd(fd, events, 0, flags);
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
	int fl = listed_all();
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

int ppoll(struct pollfd *fds, nfds_t nfds, const struct timespec *timeout, const sigset_t *mask)
{
	int fl = mask == NULL ? listed_all() : 0;
	if (fl != 0) {
		return nb_poll(fds, nfds, timespec_ms(timeout), fl);
	}
	struct timespec ts, *at = NULL;
	if (timeout != NULL) {
		ts = *timeout;   // the system call counts it down
		at = &ts;
	}
	return NB_WATCHED("ppoll", (int)syscall(SYS_ppoll, fds, nfds, at, mask, (size_t)(_NSIG / 8)));
}

static int real_pselect(int nfds, fd_set *rd, fd_set *wr, fd_set *ex, const struct timespec *timeout, const sigset_t *mask)
{
	struct timespec ts, *at = NULL;
	if (timeout != NULL) {
		ts = *timeout;
		at = &ts;
	}
	struct { const sigset_t *ss; size_t len; } with_mask = {mask, (size_t)(_NSIG / 8)};
	return (int)syscall(SYS_pselect6, nfds, rd, wr, ex, at, &with_mask);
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

// musl has these two in one object with epoll_ctl(), which Cairo's own
// epoll pulls in: the static binary keeps musl's.
#ifdef __GLIBC__
int epoll_pwait(int epfd, struct epoll_event *ev, int max, int timeout, const sigset_t *mask)
{
	int fl = mask == NULL ? listed_all() : 0;
	if (fl == 0) {
		return NB_WATCHED("epoll_wait", (int)syscall(SYS_epoll_pwait, epfd, ev, max, timeout, mask, (size_t)(_NSIG / 8)));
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
#endif

// ---- receiving ----

static int is_stream(int fd)
{
	int type = 0;
	socklen_t len = sizeof(type);
	int saved = errno;
	int stream = syscall(SYS_getsockopt, fd, SOL_SOCKET, SO_TYPE, &type, &len) == 0 && type == SOCK_STREAM;
	errno = saved;
	return stream;
}

// recvfrom() on a socket that blocks: what has arrived at once, else the
// fiber waits for the first byte, and with MSG_WAITALL on a stream for all
// of them.
static ssize_t nb_recv(int fd, void *buf, size_t len, int flags, struct sockaddr *addr, socklen_t *alen, int fl)
{
	size_t got = 0;
	int all = -1;   // not asked yet
	for (;;) {
		ssize_t r = real_recvfrom(fd, (char *)buf + got, len - got, flags | MSG_DONTWAIT, addr, alen);
		if (r > 0) {
			got += (size_t)r;
			if (got == len || !(flags & MSG_WAITALL) || (flags & MSG_PEEK)) {
				return (ssize_t)got;
			}
			if (all < 0) {
				all = is_stream(fd);
			}
			if (!all) {
				return (ssize_t)got;
			}
			continue;
		}
		if (r == 0 || (errno != EAGAIN && errno != EWOULDBLOCK)) {
			return got > 0 ? (ssize_t)got : r;
		}
		int w = wait_fd(fd, POLLIN, SO_RCVTIMEO, fl);
		if (w == 0) {
			r = real_recvfrom(fd, (char *)buf + got, len - got, flags, addr, alen);
			return r < 0 ? (got > 0 ? (ssize_t)got : r) : (ssize_t)got + r;
		}
		if (w < 0) {
			return got > 0 ? (ssize_t)got : -1;
		}
	}
}

ssize_t recvfrom(int fd, void *buf, size_t len, int flags, struct sockaddr *addr, socklen_t *alen)
{
	int fl = (flags & MSG_DONTWAIT) ? 0 : listed_all();
	if (fl == 0) {
		return NB_WATCHED("recv", real_recvfrom(fd, buf, len, flags, addr, alen));
	}
	return nb_recv(fd, buf, len, flags, addr, alen, fl);
}

ssize_t recv(int fd, void *buf, size_t len, int flags)
{
	return recvfrom(fd, buf, len, flags, NULL, NULL);
}

static ssize_t nb_recvmsg(int fd, struct msghdr *msg, int flags, int fl)
{
	if (flags & MSG_WAITALL) {
		// Filling several buffers over several waits is the kernel's to do.
		return (ssize_t)nb_handoff(SYS_recvmsg, fd, (long)msg, flags);
	}
	for (;;) {
		ssize_t r = real_recvmsg(fd, msg, flags | MSG_DONTWAIT);
		if (r >= 0 || (errno != EAGAIN && errno != EWOULDBLOCK)) {
			return r;
		}
		int w = wait_fd(fd, POLLIN, SO_RCVTIMEO, fl);
		if (w <= 0) {
			return w < 0 ? -1 : real_recvmsg(fd, msg, flags);
		}
	}
}

ssize_t recvmsg(int fd, struct msghdr *msg, int flags)
{
	int fl = (flags & MSG_DONTWAIT) ? 0 : listed_all();
	if (fl == 0) {
		return NB_WATCHED("recvmsg", real_recvmsg(fd, msg, flags));
	}
	return nb_recvmsg(fd, msg, flags, fl);
}

// ---- sending ----

// sendto() on a socket that blocks returns once all of it is sent: so
// does this, and the fiber waits whenever the socket is full.
static ssize_t nb_send(int fd, const void *buf, size_t len, int flags, const struct sockaddr *addr, socklen_t alen, int fl)
{
	size_t sent = 0;
	for (;;) {
		ssize_t r = real_sendto(fd, (const char *)buf + sent, len - sent, flags | MSG_DONTWAIT, addr, alen);
		if (r >= 0) {
			sent += (size_t)r;
			if (sent == len) {
				return (ssize_t)sent;
			}
			continue;
		}
		if (errno != EAGAIN && errno != EWOULDBLOCK) {
			return sent > 0 ? (ssize_t)sent : -1;
		}
		int w = wait_fd(fd, POLLOUT, SO_SNDTIMEO, fl);
		if (w == 0) {
			r = real_sendto(fd, (const char *)buf + sent, len - sent, flags, addr, alen);
			return r < 0 ? (sent > 0 ? (ssize_t)sent : -1) : (ssize_t)sent + r;
		}
		if (w < 0) {
			return sent > 0 ? (ssize_t)sent : -1;
		}
	}
}

ssize_t sendto(int fd, const void *buf, size_t len, int flags, const struct sockaddr *addr, socklen_t alen)
{
	int fl = (flags & MSG_DONTWAIT) ? 0 : listed_all();
	if (fl == 0) {
		return NB_WATCHED("send", real_sendto(fd, buf, len, flags, addr, alen));
	}
	return nb_send(fd, buf, len, flags, addr, alen, fl);
}

ssize_t send(int fd, const void *buf, size_t len, int flags)
{
	return sendto(fd, buf, len, flags, NULL, 0);
}

// Moves m past the n bytes that were sent. Ancillary data went with them.
static void sent_of(struct msghdr *m, size_t n)
{
	while (n > 0 && m->msg_iovlen > 0) {
		if (n >= m->msg_iov->iov_len) {
			n -= m->msg_iov->iov_len;
			m->msg_iov++;
			m->msg_iovlen--;
		} else {
			m->msg_iov->iov_base = (char *)m->msg_iov->iov_base + n;
			m->msg_iov->iov_len -= n;
			n = 0;
		}
	}
	m->msg_control = NULL;
	m->msg_controllen = 0;
}

// The rest of a sendmsg() of total bytes after its first try sent first of
// them (below 0: none, the socket was full): on a copy of the buffers'
// list, which the caller's call must leave as it was.
static ssize_t nb_sendmsg_rest(int fd, const struct msghdr *msg, int flags, ssize_t first, size_t total, int fl)
{
	struct iovec small[16];
	struct iovec *iov = msg->msg_iovlen <= 16 ? small : safe_emalloc(msg->msg_iovlen, sizeof(struct iovec), 0);
	memcpy(iov, msg->msg_iov, msg->msg_iovlen * sizeof(struct iovec));
	struct msghdr m = *msg;
	m.msg_iov = iov;
	size_t sent = 0;
	if (first > 0) {
		sent = (size_t)first;
		sent_of(&m, sent);
	}
	while (sent < total) {
		int w = wait_fd(fd, POLLOUT, SO_SNDTIMEO, fl);
		if (w < 0) {
			break;
		}
		ssize_t r = real_sendmsg(fd, &m, w == 0 ? flags : flags | MSG_DONTWAIT);
		if (r < 0) {
			if (w != 0 && (errno == EAGAIN || errno == EWOULDBLOCK)) {
				continue;
			}
			break;
		}
		sent += (size_t)r;
		sent_of(&m, (size_t)r);
		if (w == 0) {
			break;   // the call that blocks sent what the kernel sends
		}
	}
	if (iov != small) {
		int saved = errno;
		efree(iov);
		errno = saved;
	}
	return sent > 0 ? (ssize_t)sent : -1;
}

static ssize_t nb_sendmsg(int fd, const struct msghdr *msg, int flags, int fl)
{
	size_t total = 0;
	for (size_t i = 0; i < (size_t)msg->msg_iovlen; i++) {
		total += msg->msg_iov[i].iov_len;
	}
	ssize_t r = real_sendmsg(fd, msg, flags | MSG_DONTWAIT);
	if ((r >= 0 && (size_t)r == total) || (r < 0 && errno != EAGAIN && errno != EWOULDBLOCK)) {
		return r;
	}
	return nb_sendmsg_rest(fd, msg, flags, r, total, fl);
}

ssize_t sendmsg(int fd, const struct msghdr *msg, int flags)
{
	int fl = (flags & MSG_DONTWAIT) ? 0 : listed_all();
	if (fl == 0) {
		return NB_WATCHED("sendmsg", real_sendmsg(fd, msg, flags));
	}
	return nb_sendmsg(fd, msg, flags, fl);
}

// ---- read and write ----

ssize_t read(int fd, void *buf, size_t len)
{
	int fl = nb_listed();
	if (fl == 0) {
		return NB_WATCHED("read", real_read(fd, buf, len));
	}
	int kind = kind_of(fd);
	if (kind == K_FILE || (kind != K_PIPE && (fl & NB_PIPES))) {
		return real_read(fd, buf, len);
	}
	if (kind == K_SOCKET) {
		return nb_recv(fd, buf, len, 0, NULL, NULL, fl);
	}
	return wait_first(fd, POLLIN, fl) < 0 ? -1 : real_read(fd, buf, len);
}

ssize_t readv(int fd, const struct iovec *iov, int n)
{
	int fl = nb_listed();
	if (fl == 0) {
		return NB_WATCHED("readv", real_readv(fd, iov, n));
	}
	int kind = kind_of(fd);
	if (kind == K_FILE || (kind != K_PIPE && (fl & NB_PIPES))) {
		return real_readv(fd, iov, n);
	}
	if (kind == K_SOCKET) {
		struct msghdr m = {.msg_iov = (struct iovec *)iov, .msg_iovlen = (size_t)n};
		return nb_recvmsg(fd, &m, 0, fl);
	}
	return wait_first(fd, POLLIN, fl) < 0 ? -1 : real_readv(fd, iov, n);
}

// write() on a pipe that blocks returns once all of it is written: each
// try here writes what fits without waiting (pwritev2 with RWF_NOWAIT,
// all of it or nothing up to PIPE_BUF, as the kernel promises), and the
// fiber waits while the pipe is full. A kernel that has no such write
// leaves the whole call to Go.
static ssize_t nb_pipe_write(int fd, const void *buf, size_t len, int fl)
{
	size_t sent = 0;
	for (;;) {
		struct iovec v = {.iov_base = (char *)buf + sent, .iov_len = len - sent};
		ssize_t r = (ssize_t)syscall(SYS_pwritev2, fd, &v, 1, -1L, 0L, RWF_NOWAIT);
		if (r >= 0) {
			sent += (size_t)r;
			if (sent == len) {
				return (ssize_t)sent;
			}
			continue;
		}
		if (errno != EAGAIN) {
			if (sent == 0 && (errno == EOPNOTSUPP || errno == ENOSYS || errno == EINVAL)) {
				return (ssize_t)nb_handoff(SYS_write, fd, (long)buf, (long)len);
			}
			return sent > 0 ? (ssize_t)sent : -1;
		}
		int w = wait_fd(fd, POLLOUT, 0, fl);
		if (w == 0) {
			r = real_write(fd, (const char *)buf + sent, len - sent);
			return r < 0 ? (sent > 0 ? (ssize_t)sent : -1) : (ssize_t)sent + r;
		}
		if (w < 0) {
			return sent > 0 ? (ssize_t)sent : -1;
		}
	}
}

ssize_t write(int fd, const void *buf, size_t len)
{
	int fl = nb_listed();
	if (fl == 0) {
		return NB_WATCHED("write", real_write(fd, buf, len));
	}
	int kind = kind_of(fd);
	if (kind == K_FILE || (kind != K_PIPE && (fl & NB_PIPES))) {
		return real_write(fd, buf, len);
	}
	if (kind == K_SOCKET) {
		return nb_send(fd, buf, len, 0, NULL, 0, fl);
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
	int kind = kind_of(fd);
	if (kind == K_FILE || (kind != K_PIPE && (fl & NB_PIPES))) {
		return real_writev(fd, iov, n);
	}
	if (kind == K_SOCKET) {
		struct msghdr m = {.msg_iov = (struct iovec *)iov, .msg_iovlen = (size_t)n};
		return nb_sendmsg(fd, &m, 0, fl);
	}
	// Several buffers to a pipe: the wait for room is the fiber's, the rest
	// of a large one the thread's.
	return wait_first(fd, POLLOUT, fl) < 0 ? -1 : real_writev(fd, iov, n);
}

// ---- connect and accept ----

int connect(int fd, const struct sockaddr *addr, socklen_t len)
{
	int flags = listed_all();
	if (flags == 0) {
		return NB_WATCHED("connect", real_connect(fd, addr, len));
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
	struct pollfd p = {.fd = fd, .events = POLLOUT};
	int w = nb_park(&p, 1, socket_timeout(fd, SO_SNDTIMEO), flags);
	if (w == NB_DECLINED) {
		real_ppoll(&p, 1, -1);
	}
	syscall(SYS_fcntl, fd, F_SETFL, fl);
	if (w == NB_ENDED || w == NB_TIMEOUT) {
		errno = w == NB_ENDED ? ECANCELED : EINPROGRESS;   // the kernel's, at the socket's timeout
		return -1;
	}
	int err = 0;
	socklen_t el = sizeof(err);
	if (syscall(SYS_getsockopt, fd, SOL_SOCKET, SO_ERROR, &err, &el) < 0) {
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
	int fl = listed_all();
	if (fl == 0) {
		return NB_WATCHED("accept", real_accept4(fd, addr, len, flags));
	}
	for (;;) {
		if (ready_now(fd, POLLIN)) {
			return real_accept4(fd, addr, len, flags);
		}
		// A listener is never shut down for the fiber that left it.
		int w = wait_fd(fd, POLLIN, SO_RCVTIMEO, fl | NB_RAW);
		if (w <= 0) {
			return w < 0 ? -1 : real_accept4(fd, addr, len, flags);
		}
	}
}

int accept(int fd, struct sockaddr *addr, socklen_t *len)
{
	return accept4(fd, addr, len, 0);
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
		int w = nb_park(&p, 1, -1, NB_RAW);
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
	if (req == NULL || nb_listed() == 0) {
		return NB_WATCHED("sleep", real_nanosleep(req, rem));
	}
	int w = nb_park(NULL, 0, timespec_ms(req), NB_RAW);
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
		: (int)syscall(SYS_clock_nanosleep, clock, flags, req, rem);
	int err = r == 0 ? 0 : errno;
	errno = saved;
	return err;
}

// ---- waits with no descriptor: Go makes the call ----

int flock(int fd, int op)
{
	int fl = (op & LOCK_NB) || (op & ~LOCK_NB) == LOCK_UN ? 0 : nb_listed();
	if (fl == 0) {
		return NB_WATCHED("flock", (int)syscall(SYS_flock, fd, op));
	}
	int r = (int)syscall(SYS_flock, fd, op | LOCK_NB);
	if (r == 0 || errno != EWOULDBLOCK) {
		return r;
	}
	return (int)nb_handoff(SYS_flock, fd, op, 0);
}

int fsync(int fd)
{
	if (nb_listed() == 0) {
		return NB_WATCHED("fsync", (int)syscall(SYS_fsync, fd));
	}
	return (int)nb_handoff(SYS_fsync, fd, 0, 0);
}

int fdatasync(int fd)
{
	if (nb_listed() == 0) {
		return NB_WATCHED("fdatasync", (int)syscall(SYS_fdatasync, fd));
	}
	return (int)nb_handoff(SYS_fdatasync, fd, 0, 0);
}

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

ssize_t __recv_chk(int fd, void *buf, size_t len, size_t size, int flags)
{
	if (len > size) {
		__chk_fail();
	}
	return recvfrom(fd, buf, len, flags, NULL, NULL);
}

ssize_t __recvfrom_chk(int fd, void *buf, size_t len, size_t size, int flags, struct sockaddr *addr, socklen_t *alen)
{
	if (len > size) {
		__chk_fail();
	}
	return recvfrom(fd, buf, len, flags, addr, alen);
}
#endif
