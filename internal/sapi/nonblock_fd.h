#ifndef CAIRO_NONBLOCK_FD_H
#define CAIRO_NONBLOCK_FD_H

// What libc's calls (nonblock_calls.c, nonblock_sockets.c) share: the
// system calls themselves, what a descriptor is, and the wait for one.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <poll.h>
#include <signal.h>
#include <sys/socket.h>
#include <sys/syscall.h>
#include <sys/uio.h>
#include <time.h>
#include <unistd.h>

#include "nonblock.h"

static inline int real_ppoll(struct pollfd *fds, nfds_t n, int ms)
{
	struct timespec ts, *at = NULL;
	if (ms >= 0) {
		ts.tv_sec = ms / 1000;
		ts.tv_nsec = (long)(ms % 1000) * 1000000;
		at = &ts;
	}
	// The system call counts ts down, so a wait that is made again
	// (nb_again()) has the time that is left.
	for (;;) {
		sig_atomic_t signals = nb_script_signals;
		int r = (int)syscall(SYS_ppoll, fds, n, at, NULL, (size_t)(_NSIG / 8));
		if (r >= 0 || !nb_again(signals)) {
			return r;
		}
	}
}
#define real_read(fd, b, n) ((ssize_t)syscall(SYS_read, fd, b, n))
#define real_write(fd, b, n) ((ssize_t)syscall(SYS_write, fd, b, n))

// A listed entry that covers every call, not only pipes, locks and syncs.
static inline int listed_all(void)
{
	int fl = nb_listed();
	return (fl & NB_PIPES) ? 0 : fl;
}

// PHP's stream functions (NB_PIPES) read whatever stream they are given. A
// stream that an extension hands to PHP (an ssh2 channel) is read by the
// extension's library, from the connection that one of the extension's
// functions made: the thread remembers under which listed entry a socket
// was connected (nb_connected(), until it is closed), and a stream
// function's call on that socket is that entry's. Only where fibers may be
// inside the extension at the same time: one that takes turns would have
// to be entered before its library runs, and PHP does not know whose
// stream it reads until then. 0: nobody's, and the call blocks as usual.
//
// A socket pair is a pipe in both directions, which PHP hands to code as
// two streams (stream_socket_pair(), a 'socket' of proc_open()) and no
// extension connected: the thread remembers its ends (nb_paired(), until
// each is closed), and a stream function's call on one goes by the stream
// function's own flags, fl, as on a pipe.
void nb_connected(int fd, int entry);
void nb_paired(int fd);
int nb_owner_flags(int fd, int fl);

// What a call on fd goes by: the listed entry, or for a stream function
// the entry that connected fd, or its own on an end of a socket pair.
static inline int listed_on(int fd)
{
	int fl = nb_listed();
	return (fl & NB_PIPES) ? nb_owner_flags(fd, fl) : fl;
}

// What the thread has seen descriptor fd to be.
enum { K_UNKNOWN, K_FILE, K_PIPE, K_SOCKET, K_TERMINAL, K_OTHER };
int nb_kind_of(int fd);

// A socket's own timeout (SO_RCVTIMEO, SO_SNDTIMEO) in milliseconds; -1:
// none, or not a socket.
int nb_socket_timeout(int fd, int option);

// The call on fd would block: waits as the kernel would for it, for the
// socket's own timeout at most (option: SO_RCVTIMEO or SO_SNDTIMEO, 0 for
// none). Returns 1 to make the call again, 0 to make it as it is (the
// fiber cannot wait here), -1 to fail it with errno: EAGAIN for a
// descriptor that does not block and at the timeout, ECANCELED when the
// context ended.
int nb_wait_fd(int fd, short events, int option, int flags);

// Whether fd is ready for events now.
int nb_ready_now(int fd, short events);

// read(), write(), readv() and writev() of a socket are these.
typedef struct {
	struct sockaddr *addr;   // recvfrom()'s; NULL: nobody asked
	socklen_t *len;
} nb_from;
typedef struct {
	const struct sockaddr *addr;   // sendto()'s; NULL: the socket's peer
	socklen_t len;
} nb_to;
ssize_t nb_recv(int fd, void *buf, size_t len, int flags, const nb_from *from, int fl);
ssize_t nb_send(int fd, const void *buf, size_t len, int flags, const nb_to *to, int fl);
ssize_t nb_recvmsg(int fd, struct msghdr *msg, int flags, int fl);
ssize_t nb_sendmsg(int fd, const struct msghdr *msg, int flags, int fl);

#endif
