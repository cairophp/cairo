#ifndef CAIRO_NONBLOCK_H
#define CAIRO_NONBLOCK_H

#include <poll.h>
#include <signal.h>
#include <stdbool.h>
#include <stdint.h>

#include "extension.h"

// libc's waiting calls on the fiber, for the listed extensions. nonblock.c
// has the list and the turns, nonblock_each.c the gate of a connection,
// nonblock_roots.c which connection an object belongs to, nonblock_wait.c how a fiber waits and what Go
// does in its place, nonblock_calls.c, nonblock_sockets.c and
// nonblock_sysv.c libc's calls, nonblock_libc.c the ones that wait inside
// libc, nonblock_free.c the waits of an object that goes.
extern const cairo_extension cairo_nonblock;
extern const cairo_extension cairo_fifo_open;   // fifo_open.c

// What an entry of the list says (NonBlocking in nonblocking.php).
#define NB_CONCURRENT 1   // fibers of a thread are inside the extension at the same time
#define NB_TURNS 2        // one fiber of a thread at a time: the others wait at its functions
#define NB_RAW 4          // PHP code speaks the protocol: nb_park() leaves the sockets as they are (a recv or a send that a context ends cuts its own)
#define NB_PIPES 8        // only reads and writes of pipes and terminals, locks and syncs: a socket below a stream is the entry's that connected it
#define NB_EACH 16        // one fiber of a thread at a time on each connection, the object a call is made on (nonblock_each.c)
#define NB_SLEEPS 32      // the library's sleeps and its waits in flock(), and nothing else: SQLite sleeps between two looks at a lock, a session's file is locked

// The entry's flags when the call that is being made is a listed
// extension's, in a fiber; 0 for every other call, and for every call of an
// entry with NB_SLEEPS. errno stays as it was.
int nb_listed(void);

// nb_listed() for a sleep and for flock(), which an entry with NB_SLEEPS
// has listed.
int nb_listed_sleep(void);

// nb_listed(), and which entry of the process it is: -1 when there is none
// or when it is not a function's (an object that goes).
int nb_listed_under(int *entry);

// An entry's flags on this thread; 0: not listed here, or SQLite's while
// connections share a cache (nonblock_sqlite.c).
int nb_flags_of(int entry);

enum { NB_READY = 1, NB_DECLINED = 0, NB_TIMEOUT = -1, NB_ENDED = -2 };
#define NB_CLOSED (-3)   // what Hooks::waitFds says of a descriptor that was closed: nb_park() says ended

// Parks the fiber until one of fds is ready or ms (-1: none) pass. Says
// ready, timed out, declined (block as usual) or ended: the context did, an
// exception is thrown, and unless flags has NB_RAW the sockets are cut
// (cairo_hook_cut()), so that the answer to what was asked is never read as
// another's.
// Ended as well, with nothing thrown, where flags has NB_RAW: another fiber
// closed one of fds, and waits until this one has left its call
// (nb_closing()). errno stays as it was.
int nb_park(const struct pollfd *fds, nfds_t n, int ms, int flags);

// close(fd) while a fiber of the thread waits on sockets. nb_closing(),
// before the close, ends the wait of the one on fd and returns its id, or
// 0; nb_closed(), after it, returns once that fiber has left its call: PHP
// frees what belongs to a descriptor right after it closed it. Not where
// fibers cannot switch, and not for a fiber that waits inside a library
// (no NB_RAW): the library's own code would give the connection up there a
// second time, while the fiber that closes is in the middle of doing so.
// That wait goes on, as it would with nothing here. errno stays as it was.
long nb_closing(int fd);
void nb_closed(long wait);

// The calls that have no descriptor to wait on, which Go makes while the
// fiber is parked (fileWait in nonblock.go has the same numbers).
// NB_LIBC is a call that waits inside libc (nonblock_libc.c): fd is the id
// Go gave it.
enum { NB_FSYNC = 2, NB_FDATASYNC = 3, NB_LIBC = 4 };
#define NB_NOT_MADE 1

// Has Go make call on fd (arg: flock()'s operation). Returns what the call
// did, 0 or -1 with its errno (ECANCELED: the context ended first, an
// exception is thrown, and a lock that comes later is given back), or
// NB_NOT_MADE where the fiber cannot wait: the caller makes it.
int nb_handoff(int call, int fd, int arg);

// App::detectBlocking(): a call that is not listed is timed, and one that
// held the thread for the threshold or longer is reported with the PHP
// function that made it. begin returns 0 when nothing is to be timed.
int64_t nb_watch_begin(void);
void nb_watch_end(int64_t began, const char *call);

#define NB_WATCHED(call, expr) __extension__({ \
	int64_t nb_began_ = nb_watch_begin(); \
	__typeof__(expr) nb_r_ = (expr); \
	if (nb_began_ != 0) { \
		nb_watch_end(nb_began_, call); \
	} \
	nb_r_; })

// A wait that holds its thread ends with EINTR when the handler of a signal
// ran on the thread, and Go has a handler for nearly every signal: it
// preempts its threads with one (SIGURG), and a child's exit can land on
// any thread. Under PHP itself those signals are ignored and the wait goes
// on. So a call that never comes back by itself after a handler (a sleep,
// poll, select, epoll, a System V queue or semaphore) is made again for the
// time that is left, unless something of PHP's wants the thread: a signal
// that the script handles ran here (signals.c counts them), or the VM was
// asked to interrupt (a deadline, PHP's own timer). nb_again() says so
// after a call that failed, given the count from before the call; on a
// thread that is not PHP's it always says no.
extern __thread volatile sig_atomic_t nb_script_signals;
bool nb_again(sig_atomic_t before);

// The milliseconds of a wait that is made again: what is left until the
// time it began with (cairo_mono_ns()), and timeout itself where that
// counts no time (0, or less for no end).
int nb_ms_left(int timeout, int64_t until);

// A listed call is about to wait on a descriptor that another fiber of the
// thread waits on, which is refused: reported with the function that made
// it, because what follows (the call fails, its connection is shut) says
// little of why.
void nb_report_shared(void);

// As a PHP request shuts down, once the stacks of its fibers are freed: the
// waits of libraries that were on them.
void nb_wait_stacks_freed(void);

// After a PHP request: what nonblock_wait.c kept of it.
void nb_wait_request_end(void);

#endif
