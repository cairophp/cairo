// libc's waiting calls on sockets, defined by the binary (see
// nonblock_calls.c). A listed call waits on the fiber and is otherwise the
// call that blocks: the socket's own timeout ends it, a send returns once
// all of it is sent, and MSG_WAITALL fills the buffer.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <string.h>

#include <php.h>

#include "hooks.h"
#include "nonblock_fd.h"
#include "own.h"

#define real_recvfrom(fd, b, n, f, a, l) ((ssize_t)syscall(SYS_recvfrom, fd, b, n, f, a, l))
#define real_sendto(fd, b, n, f, a, l) ((ssize_t)syscall(SYS_sendto, fd, b, n, f, a, l))
#define real_connect(fd, a, l) ((int)syscall(SYS_connect, fd, a, l))
#define real_accept4(fd, a, l, f) ((int)syscall(SYS_accept4, fd, a, l, f))

#if defined(__GLIBC__) || LONG_MAX == INT_MAX
#define real_recvmsg(fd, m, f) ((ssize_t)syscall(SYS_recvmsg, fd, m, f))
#define real_sendmsg(fd, m, f) ((ssize_t)syscall(SYS_sendmsg, fd, m, f))
#else
// musl's struct msghdr has an int where the kernel's has a size_t, with
// padding beside it, which a caller that sets field by field leaves as it
// was: the kernel would read it as part of the length. musl's own functions,
// which the binary's stand in front of, clear it in a copy, and so do these.
static ssize_t real_recvmsg(int fd, struct msghdr *msg, int flags)
{
	struct msghdr m = *msg;
	m.__pad1 = m.__pad2 = 0;
	ssize_t r = syscall(SYS_recvmsg, fd, &m, flags);
	*msg = m;
	return r;
}

static ssize_t real_sendmsg(int fd, const struct msghdr *msg, int flags)
{
	// Room for 255 descriptors, as musl has it.
	struct cmsghdr control[CMSG_SPACE(255 * sizeof(int)) / sizeof(struct cmsghdr) + 1];
	struct msghdr m = *msg;
	m.__pad1 = m.__pad2 = 0;
	if (m.msg_controllen > sizeof(control)) {
		errno = ENOMEM;
		return -1;
	}
	if (m.msg_controllen > 0) {
		memcpy(control, m.msg_control, m.msg_controllen);
		m.msg_control = control;
		for (struct cmsghdr *c = CMSG_FIRSTHDR(&m); c != NULL; c = CMSG_NXTHDR(&m, c)) {
			c->__pad1 = 0;
		}
	}
	return syscall(SYS_sendmsg, fd, &m, flags);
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

// The wait of a recv or a send. A context that ends it leaves a question
// open on a connection, or half a message. A library's connection is cut
// by nb_park(); one that PHP code speaks on (NB_RAW) is cut here, because
// the exception passes through that code as through any other, and whoever
// has the socket next would read the late answer as their own. Not a
// datagram socket, where no message follows from another, and not where
// the wait ended for another reason: a socket that another fiber closed
// under it, or waits on.
static int wait_for(int fd, short events, int option, int fl)
{
	int w = nb_wait_fd(fd, events, option, fl);
	if (w < 0 && errno == ECANCELED && (fl & NB_RAW) && cairo_hook_ended() && is_stream(fd)) {
		cairo_hook_cut(fd);
	}
	return w;
}

// recvfrom() on a socket that blocks: what has arrived at once, else the
// fiber waits for the first byte, and with MSG_WAITALL on a stream for all
// of them.
ssize_t nb_recv(int fd, void *buf, size_t len, int flags, const nb_from *from, int fl)
{
	struct sockaddr *addr = from != NULL ? from->addr : NULL;
	socklen_t *alen = from != NULL ? from->len : NULL;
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
		int w = wait_for(fd, POLLIN, SO_RCVTIMEO, fl);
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
	int fl = (flags & MSG_DONTWAIT) ? 0 : listed_on(fd);
	if (fl == 0) {
		return NB_WATCHED("recv", real_recvfrom(fd, buf, len, flags, addr, alen));
	}
	nb_from from = {addr, alen};
	return nb_recv(fd, buf, len, flags, &from, fl);
}

ssize_t recv(int fd, void *buf, size_t len, int flags)
{
	return recvfrom(fd, buf, len, flags, NULL, NULL);
}

ssize_t nb_recvmsg(int fd, struct msghdr *msg, int flags, int fl)
{
	if (flags & MSG_WAITALL) {
		// Filling several buffers over several waits is the kernel's to do:
		// the fiber waits for the first bytes, the thread for the rest.
		int w = nb_ready_now(fd, POLLIN) ? 1 : wait_for(fd, POLLIN, SO_RCVTIMEO, fl);
		return w < 0 ? -1 : real_recvmsg(fd, msg, flags);
	}
	for (;;) {
		ssize_t r = real_recvmsg(fd, msg, flags | MSG_DONTWAIT);
		if (r >= 0 || (errno != EAGAIN && errno != EWOULDBLOCK)) {
			return r;
		}
		int w = wait_for(fd, POLLIN, SO_RCVTIMEO, fl);
		if (w <= 0) {
			return w < 0 ? -1 : real_recvmsg(fd, msg, flags);
		}
	}
}

ssize_t recvmsg(int fd, struct msghdr *msg, int flags)
{
	int fl = (flags & MSG_DONTWAIT) ? 0 : listed_on(fd);
	if (fl == 0) {
		return NB_WATCHED("recvmsg", real_recvmsg(fd, msg, flags));
	}
	return nb_recvmsg(fd, msg, flags, fl);
}

// ---- sending ----

// sendto() on a socket that blocks returns once all of it is sent: so
// does this, and the fiber waits whenever the socket is full.
ssize_t nb_send(int fd, const void *buf, size_t len, int flags, const nb_to *to, int fl)
{
	const struct sockaddr *addr = to != NULL ? to->addr : NULL;
	socklen_t alen = to != NULL ? to->len : 0;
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
		int w = wait_for(fd, POLLOUT, SO_SNDTIMEO, fl);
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
	int fl = (flags & MSG_DONTWAIT) ? 0 : listed_on(fd);
	if (fl == 0) {
		return NB_WATCHED("send", real_sendto(fd, buf, len, flags, addr, alen));
	}
	nb_to to = {addr, alen};
	return nb_send(fd, buf, len, flags, &to, fl);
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

// m is the caller's message on a copy of its buffers' list, which the
// caller's call must leave as it was.
static void on_copy(struct iovec *iov, size_t n, struct msghdr *m, const struct msghdr *msg)
{
	memcpy(iov, msg->msg_iov, n * sizeof(*iov));
	*m = *msg;
	m->msg_iov = iov;
}

// The rest of a sendmsg() of total bytes after its first try sent first of
// them (below 0: none, the socket was full).
static ssize_t rest_of(int fd, struct msghdr *m, int flags, ssize_t first, size_t total, int fl)
{
	size_t sent = 0;
	if (first > 0) {
		sent = (size_t)first;
		sent_of(m, sent);
	}
	while (sent < total) {
		int w = wait_for(fd, POLLOUT, SO_SNDTIMEO, fl);
		if (w < 0) {
			break;
		}
		ssize_t r = real_sendmsg(fd, m, w == 0 ? flags : flags | MSG_DONTWAIT);
		if (r < 0) {
			if (w != 0 && (errno == EAGAIN || errno == EWOULDBLOCK)) {
				continue;
			}
			break;
		}
		sent += (size_t)r;
		sent_of(m, (size_t)r);
		if (w == 0) {
			break;   // the call that blocks sent what the kernel sends
		}
	}
	return sent > 0 ? (ssize_t)sent : -1;
}

// A long list of buffers is copied into the request's memory, which goes
// with the request where the fiber that waits here never goes on.
static ssize_t nb_sendmsg_rest(int fd, const struct msghdr *msg, int flags, ssize_t first, size_t total, int fl)
{
	size_t n = (size_t)msg->msg_iovlen;
	struct msghdr m;
	if (n <= 16) {
		struct iovec small[16];
		on_copy(small, n, &m, msg);
		return rest_of(fd, &m, flags, first, total, fl);
	}
	ssize_t sent;
	int saved;
	{
		OWN_MEM(struct iovec, list);
		mem_new(list, n);
		on_copy(mem_span(list), &m, msg);
		sent = rest_of(fd, &m, flags, first, total, fl);
		saved = errno;
	}
	errno = saved;   // as the send left it, whatever freeing the list did
	return sent;
}

ssize_t nb_sendmsg(int fd, const struct msghdr *msg, int flags, int fl)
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
	int fl = (flags & MSG_DONTWAIT) ? 0 : listed_on(fd);
	if (fl == 0) {
		return NB_WATCHED("sendmsg", real_sendmsg(fd, msg, flags));
	}
	return nb_sendmsg(fd, msg, flags, fl);
}

// ---- a socket pair ----

// PHP makes one for stream_socket_pair() and for a 'socket' of proc_open(),
// and its ends are read and written with the stream functions.
int socketpair(int domain, int type, int protocol, int sv[2])
{
	int r = (int)syscall(SYS_socketpair, domain, type, protocol, sv);
	if (r == 0) {
		nb_paired(sv[0]);
		nb_paired(sv[1]);
	}
	return r;
}

// ---- connect and accept ----

int connect(int fd, const struct sockaddr *addr, socklen_t len)
{
	int entry;
	int flags = nb_listed_under(&entry);
	if (flags == 0 || (flags & NB_PIPES)) {
		return NB_WATCHED("connect", real_connect(fd, addr, len));
	}
	if (!(flags & NB_RAW)) {
		nb_connected(fd, entry);   // a library's connection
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
	int w = nb_park(&p, 1, nb_socket_timeout(fd, SO_SNDTIMEO), flags);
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
		if (nb_ready_now(fd, POLLIN)) {
			return real_accept4(fd, addr, len, flags);
		}
		// A listener is never shut down for the fiber that left it.
		int w = nb_wait_fd(fd, POLLIN, SO_RCVTIMEO, fl | NB_RAW);
		if (w <= 0) {
			return w < 0 ? -1 : real_accept4(fd, addr, len, flags);
		}
	}
}

int accept(int fd, struct sockaddr *addr, socklen_t *len)
{
	return accept4(fd, addr, len, 0);
}

#ifdef __GLIBC__
extern void __chk_fail(void) __attribute__((noreturn));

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
