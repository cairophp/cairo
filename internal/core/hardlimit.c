// PHP has two memory limits (8.6, and the 8.3 to 8.5 that Cairo builds). Past
// memory_limit a request gets its fatal error at the next safe point. An
// allocation that would pass the hard limit (memory_hard_limit_percent of
// memory_limit, twice it by default) and that cannot fail ends the process at
// once: zend_mm_hard_limit_error() prints where and calls _exit(137). Under
// PHP-FPM that process is one request's. Here it is the server's, with every
// request of every thread.
//
// So the binary defines _exit(), which a library's call finds before libc's
// (the executable's symbols come first, and the static binary has no
// other). On a PHP thread of a server, inside a PHP request, status 137 is
// what passing memory_limit was before there were two limits, at the same
// places of the allocator: a fatal error, which ends the PHP request of the
// thread (the request's own in classic mode; else the thread's, which the
// supervisor starts anew). It is that for a script that a program serves as
// well (script_fatal.c), also on the program's own thread, where only the
// script ends. Every other call is the system call.
//
// Before it exits there PHP removes the temporary files of every thread
// (zend_on_hard_exit, from 8.3.38, 8.4.29, 8.5.14 and 8.6.1 on), and takes
// the lock of their list for good: it means to end the process. A request
// that ends alone must do neither. The other requests still have their
// files, and the next one to make a temporary file, or to pass the limit,
// would wait for that lock for ever, with its thread. So Cairo's function is
// in the place of PHP's.

#include <sys/syscall.h>
#include <unistd.h>

#include <php.h>

#include "hardlimit.h"
#include "script_fatal.h"
#include "own.h"

// What reporting the error may allocate: the heap is at its limit.
#define ROOM (4 << 20)

static __thread bool serving;     // the thread is in a PHP request of the server
static pid_t server;              // the server's process, set before its threads start and only read then
static __thread bool reporting;

// Not in every PHP that Cairo builds with: then it has no address.
extern ZEND_API void (*zend_on_hard_exit)(void) __attribute__((weak));
static void (*php_on_hard_exit)(void);

void cairo_hardlimit_request(bool on)
{
	serving = on;
	reporting = false;
}

void cairo_hardlimit_reported(void)
{
	reporting = false;
}

// Whether the hard limit ends the PHP request of this thread and not the
// process. Not in a child that PHP forked, and not where PHP has nowhere to
// return to (between two steps of a request's start or shutdown).
static bool ends_the_request(void)
{
	return (serving || (tsrm_get_ls_cache() != NULL && cairo_script_runs())) && server == getpid() && EG(bailout) != NULL;
}

static void on_hard_exit(void)
{
	if (!ends_the_request()) {
		php_on_hard_exit();
	}
}

void cairo_hardlimit_init(void)
{
	server = getpid();
	if (&zend_on_hard_exit != NULL && zend_on_hard_exit != NULL) {
		php_on_hard_exit = zend_on_hard_exit;
		zend_on_hard_exit = on_hard_exit;
	}
}

void _exit(int status)
{
	if (status == 137 && ends_the_request()) {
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
