// pcntl_wait(), pcntl_waitpid() and pcntl_waitid(): a script's wait for a
// child that it started suspends the fiber that waits and no other. The
// fiber waits here until a child is there to be taken, which the kernel
// tells without taking it (WNOWAIT), and then PHP's own function takes it
// and does the rest. So a wait that its context ends (a timeout) leaves the
// child where it is, and the next wait finds it. The binary's own wait4()
// does not: whoever calls that one has given the child up (nonblock_calls.c).

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <errno.h>
#include <poll.h>
#include <sys/syscall.h>
#include <sys/wait.h>
#include <unistd.h>

#include <php.h>

#include "hooks.h"
#include "nonblock.h"
#include "own.h"

enum { WAIT, WAITPID, WAITID, WAITS };

static const char *const names[WAITS] = {"pcntl_wait", "pcntl_waitpid", "pcntl_waitid"};
static zif_handler originals[WAITS];

// Whether a wait for one child asks for its end alone, which a pidfd tells.
static bool for_its_end(idtype_t type, int flags)
{
	return type == P_PID && (flags & (WSTOPPED | WCONTINUED)) == 0;
}

// Suspends the fiber until waitid() with these flags has a child to answer
// with. False where the wait ended with an exception thrown. True also for a
// wait that is PHP's alone: one that fails, one that does not wait (WNOHANG)
// and one of code that cannot suspend.
//
// Nothing tells of a child that is any of several, or that stops, but
// SIGCHLD, which is the script's to handle: such a wait looks again after
// 1 ms, 2, 4, 8, and every 16 ms from then on, as the wait for a file lock.
static bool until_there(idtype_t type, id_t id, int flags)
{
	if ((flags & WNOHANG) || nb_listed_sleep() == 0) {
		return true;
	}
	struct pollfd child = {.fd = -1, .events = POLLIN};
	int w = NB_READY;
	for (int ms = 1; w == NB_READY || w == NB_TIMEOUT; ms = ms < 16 ? ms * 2 : 16) {
		siginfo_t there = {0};
		if (waitid(type, id, &there, flags | WNOHANG | WNOWAIT) != 0 || there.si_pid != 0) {
			break;
		}
		if (child.fd < 0 && for_its_end(type, flags)) {
			child.fd = (int)syscall(SYS_pidfd_open, (pid_t)id, 0);
		}
		w = child.fd >= 0 ? nb_park(&child, 1, -1, NB_RAW) : nb_park(NULL, 0, ms, NB_RAW);
	}
	if (child.fd >= 0) {
		close(child.fd);
	}
	return w != NB_ENDED;
}

// The children that wait4() means by pid.
static bool until_child(zend_long pid, zend_long options)
{
	int flags = (int)options | WEXITED;   // WUNTRACED is WSTOPPED, and the others have one name
	pid_t p = (pid_t)pid;
	if (p > 0) {
		return until_there(P_PID, (id_t)p, flags);
	}
	return p == -1 ? until_there(P_ALL, 0, flags) : until_there(P_PGID, (id_t)-(int64_t)p, flags);
}

// pcntl_wait(&$status, int $flags = 0, &$resource_usage = []): int
static ZEND_NAMED_FUNCTION(cairo_pcntl_wait)
{
	zval *status, *usage = NULL;
	zend_long options = 0;
	ZEND_PARSE_PARAMETERS_START(1, 3)
		Z_PARAM_ZVAL(status)
		Z_PARAM_OPTIONAL
		Z_PARAM_LONG(options)
		Z_PARAM_ZVAL(usage)
	ZEND_PARSE_PARAMETERS_END();
	(void)status;
	(void)usage;
	if (ZEND_NUM_ARGS() >= 2) {
		cairo_read_as(execute_data, 2, options);
	}
	if (until_child(-1, options)) {
		originals[WAIT](INTERNAL_FUNCTION_PARAM_PASSTHRU);
	}
}

// pcntl_waitpid(int $process_id, &$status, int $flags = 0, &$resource_usage = []): int
static ZEND_NAMED_FUNCTION(cairo_pcntl_waitpid)
{
	zval *status, *usage = NULL;
	zend_long pid, options = 0;
	ZEND_PARSE_PARAMETERS_START(2, 4)
		Z_PARAM_LONG(pid)
		Z_PARAM_ZVAL(status)
		Z_PARAM_OPTIONAL
		Z_PARAM_LONG(options)
		Z_PARAM_ZVAL(usage)
	ZEND_PARSE_PARAMETERS_END();
	(void)status;
	(void)usage;
	cairo_read_as(execute_data, 1, pid);
	if (ZEND_NUM_ARGS() >= 3) {
		cairo_read_as(execute_data, 3, options);
	}
	if (until_child(pid, options)) {
		originals[WAITPID](INTERNAL_FUNCTION_PARAM_PASSTHRU);
	}
}

// pcntl_waitid(int $idtype = P_ALL, ?int $id = null, &$info = [],
// int $flags = WEXITED, &$resource_usage = []): bool, from PHP 8.4 on.
static ZEND_NAMED_FUNCTION(cairo_pcntl_waitid)
{
	zval *info = NULL, *usage = NULL;
	zend_long type = P_ALL, id = 0, flags = WEXITED;
	bool no_id = true;
	ZEND_PARSE_PARAMETERS_START(0, 5)
		Z_PARAM_OPTIONAL
		Z_PARAM_LONG(type)
		Z_PARAM_LONG_OR_NULL(id, no_id)
		Z_PARAM_ZVAL(info)
		Z_PARAM_LONG(flags)
		Z_PARAM_ZVAL(usage)
	ZEND_PARSE_PARAMETERS_END();
	(void)info;
	(void)usage;
	if (ZEND_NUM_ARGS() >= 1) {
		cairo_read_as(execute_data, 1, type);
	}
	if (ZEND_NUM_ARGS() >= 2 && !no_id) {
		cairo_read_as(execute_data, 2, id);
	}
	if (ZEND_NUM_ARGS() >= 4) {
		cairo_read_as(execute_data, 4, flags);
	}
	if (until_there((idtype_t)type, (id_t)id, (int)flags)) {
		originals[WAITID](INTERNAL_FUNCTION_PARAM_PASSTHRU);
	}
}

static const zif_handler handlers[WAITS] = {cairo_pcntl_wait, cairo_pcntl_waitpid, cairo_pcntl_waitid};

// Module startup, after signals.c has taken pcntl away from a server.
static void startup(void)
{
	for (int i = 0; i < WAITS; i++) {
		zend_function *fn = zend_hash_str_find_ptr(CG(function_table), names[i], strlen(names[i]));
		if (fn != NULL && fn->type == ZEND_INTERNAL_FUNCTION) {
			originals[i] = fn->internal_function.handler;
			fn->internal_function.handler = handlers[i];
		}
	}
}

const cairo_extension cairo_pcntl_waits = {.startup = startup};
