// App::detectBlocking(): the report a PHP thread makes of the code that kept
// it busy. Go's detector (blocking.go) says for how long and interrupts the
// thread, which makes the report in whatever fiber is running.

#include <stdatomic.h>

#include <php.h>

#include "blocking.h"
#include "own.h"

// By thread id; > 0: report that the running code blocked the thread this long.
static atomic_int blocked_ms[CAIRO_MAX_THREADS];

void cairo_report_blocking(int tid, int ms)
{
	if (tid >= 0 && tid < CAIRO_MAX_THREADS) {
		atomic_store(&blocked_ms[tid], ms);
	}
}

// The thread's interrupt: Cairo\Internal\reportBlocking() logs where the
// fiber is.
static void cairo_blocking_interrupt(int tid)
{
	int ms = atomic_exchange(&blocked_ms[tid], 0);
	if (ms <= 0) {
		return;
	}
	OWN_ARGS(args, 1);
	OWN_VAL(ret);
	ZVAL_LONG(arg(args, 0), ms);
	own_call("Cairo\\Internal\\reportBlocking", args, &ret);
}

const cairo_extension cairo_blocking = {.interrupt = cairo_blocking_interrupt};
