// The threads that run PHP: the request threads, and the thread that boots
// PHP and at the end shuts it down. What each runs is in cairo.c.

#include <pthread.h>
#include <signal.h>
#include <stdbool.h>
#include <string.h>

#include "alloc_trim.h"
#include "cairo.h"
#include "outbox.h"
#include "own.h"

// PHP's threads are created here in C, not by Go: the request threads, the
// thread that boots PHP and runs server.php (cairo_boot_start()), and
// `cairo php`'s (cli.c). PHP runs each fiber on its own C stack, and Go
// accepts a call from a stack it does not know only on a thread it did not
// create: on one of its own it keeps the stack bounds it made, and a call
// from a fiber's stack fails Go's stack check and ends the process. So
// cairo_* functions and the log called inside a fiber work on each of them.
int cairo_php_thread(pthread_t *th, void *(*fn)(void *), void *arg, bool detached)
{
	pthread_attr_t attr;
	pthread_attr_init(&attr);
	pthread_attr_setstacksize(&attr, 16 * 1024 * 1024);
	if (detached) {
		pthread_attr_setdetachstate(&attr, PTHREAD_CREATE_DETACHED);
	}
	int rc = pthread_create(th, &attr, fn, arg);
	pthread_attr_destroy(&attr);
	return rc;
}

// SIGPROF (Go's CPU profiler, a process-wide timer) goes to Go's own
// threads: Go's handler aborts when it lands on a C thread while that runs
// Go code from a callback. Cairo sets max_execution_time=0 and stops PHP at
// deadlines itself, so PHP has no use for it here.
static void cairo_php_thread_signals(void)
{
	sigset_t prof;
	sigemptyset(&prof);
	sigaddset(&prof, SIGPROF);
	pthread_sigmask(SIG_BLOCK, &prof, NULL);
}

// What a request thread is started with: its number, and the name of the
// runtime's file behind it, with its zero.
typedef struct {
	int tid;
	char file[];
} cairo_thread_arg;

static cairo_thread_arg *given(void *p)
{
	return p;
}
// unsafe: a thread's argument is what cairo_thread_start() gave to
// pthread_create() (libc_tailed_give()): the thread's to free once it runs,
// and the starter's again where no thread was made.
MAKES_LIBC(given);

// Runs the thread's PHP with what its starter gave it, which is freed as
// this returns.
static int cairo_thread_ran(void *p, int *tid)
{
	OWN_LIBC(cairo_thread_arg, arg);
	libc_new(arg, given, p);
	*tid = libc_of(arg)->tid;
	return cairo_thread_run(*tid, libc_of(arg)->file);
}

static void *cairo_thread_main(void *p)
{
	cairo_php_thread_signals();
	int tid;
	int status = cairo_thread_ran(p, &tid);
	// The thread's PHP freed its memory as it ended; the allocator gives it
	// back to the system only when asked (alloc_trim.c).
	cairo_alloc_trim(true);
	cairo_outbox_exit(tid, status);
	return NULL;
}

int cairo_thread_start(int tid, const char *runtime_file)
{
	size_t n = strlen(runtime_file) + 1;
	OWN_LIBC_TAILED(cairo_thread_arg, arg);
	if (!libc_tailed_new(arg, n)) {
		return -1;
	}
	libc_tailed_set(arg, tid, tid);
	libc_tailed_write(arg, file, 0, runtime_file, n);
	cairo_thread_arg *sent = libc_tailed_give(arg);
	pthread_t th;
	if (cairo_php_thread(&th, cairo_thread_main, sent, true) != 0) {
		OWN_LIBC(cairo_thread_arg, back);
		libc_new(back, given, sent);
		return -1;
	}
	return 0;
}

// The thread that boots PHP, runs server.php and, at the end, shuts PHP
// down: PHP wants both on the same thread. Made in C as the request
// threads are (cairo_php_thread()), it boots while cairo_boot_start()
// waits, then waits for cairo_boot_stop().
static struct {
	pthread_t th;
	pthread_mutex_t mu;
	pthread_cond_t cv;
	const char *file, *php_ini, *ini;
	bool no_ini, booted, stop;
	int status;
} cairo_booting = {.mu = PTHREAD_MUTEX_INITIALIZER, .cv = PTHREAD_COND_INITIALIZER};

static void *cairo_boot_main(void *p)
{
	(void)p;
	cairo_php_thread_signals();
	int status = cairo_boot(cairo_booting.file, cairo_booting.php_ini, cairo_booting.no_ini, cairo_booting.ini);
	pthread_mutex_lock(&cairo_booting.mu);
	cairo_booting.status = status;
	cairo_booting.booted = true;
	pthread_cond_broadcast(&cairo_booting.cv);
	while (!cairo_booting.stop) {
		pthread_cond_wait(&cairo_booting.cv, &cairo_booting.mu);
	}
	pthread_mutex_unlock(&cairo_booting.mu);
	cairo_booting.status = cairo_shutdown();
	return NULL;
}

// Runs cairo_boot() on the boot thread and returns its status; -1 when the
// thread could not be made. The strings stay the caller's until
// cairo_boot_stop() has returned.
int cairo_boot_start(const char *runtime_file, const char *php_ini, bool no_ini, const char *ini)
{
	cairo_booting.file = runtime_file;
	cairo_booting.php_ini = php_ini;
	cairo_booting.no_ini = no_ini;
	cairo_booting.ini = ini;
	if (cairo_php_thread(&cairo_booting.th, cairo_boot_main, NULL, false) != 0) {
		return -1;
	}
	pthread_mutex_lock(&cairo_booting.mu);
	while (!cairo_booting.booted) {
		pthread_cond_wait(&cairo_booting.cv, &cairo_booting.mu);
	}
	int status = cairo_booting.status;
	pthread_mutex_unlock(&cairo_booting.mu);
	return status;
}

// Has the boot thread shut PHP down, waits until it has, and returns PHP's
// exit status, which the script's shutdown functions have set by then.
int cairo_boot_stop(void)
{
	pthread_mutex_lock(&cairo_booting.mu);
	cairo_booting.stop = true;
	pthread_cond_broadcast(&cairo_booting.cv);
	pthread_mutex_unlock(&cairo_booting.mu);
	pthread_join(cairo_booting.th, NULL);
	return cairo_booting.status;
}
