// PHP 8.6 has two memory limits. Past memory_limit a request gets its fatal
// error at the next safe point. An allocation that would pass the hard limit
// (memory_hard_limit_percent of memory_limit, twice it by default) and that
// cannot fail ends the process at once: zend_mm_hard_limit_error() prints
// where and calls _exit(137). Under PHP-FPM that process is one request's.
// Here it is the server's, with every request of every thread.
//
// So the binary defines _exit(), which a library's call finds before libc's
// (the executable's symbols come first, and the static binary has no
// other). On a PHP thread of a server, inside a PHP request, status 137 is
// what passing memory_limit was up to PHP 8.5, at the same places of the
// allocator: a fatal error, which ends the PHP request of the thread (the
// request's own in classic mode; else the thread's, which the supervisor
// starts anew). Every other call is the system call.

#include <sys/syscall.h>
#include <unistd.h>

#include <php.h>

#include "hardlimit.h"
#include "own.h"

// What reporting the error may allocate: the heap is at its limit.
#define ROOM (4 << 20)

static __thread bool serving;     // the thread is in a PHP request of the server
static __thread pid_t server;     // the server's process, asked once: no system call for each request
static __thread bool reporting;

void cairo_hardlimit_request(bool on)
{
	if (on && server == 0) {
		server = getpid();
	}
	serving = on;
	reporting = false;
}

void _exit(int status)
{
	// Not in a child that PHP forked, and not where PHP has nowhere to
	// return to (between two steps of a request's start or shutdown).
	if (status == 137 && serving && server == getpid() && EG(bailout) != NULL) {
		if (!reporting) {
			reporting = true;
			zend_set_memory_limit(zend_memory_usage(true) + ROOM);
			zend_error_noreturn(E_ERROR, "Hard memory limit exhausted (PHP's own line before this one has the sizes): the PHP request ends, not the server");
		}
		zend_bailout();   // the report itself reached the limit
	}
	for (;;) {
		syscall(SYS_exit_group, status);
	}
}
