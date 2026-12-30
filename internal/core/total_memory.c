// The server's memory, and the requests that wait for it.
//
// Each request can have memory_limit (request_memory.c), so many of them at a
// time can have more than there is, and then the system ends the process with
// all of them. So once the PHP threads together have as much as the limit
// (three quarters of the container's memory unless the app says otherwise:
// memorylimit.go), a thread that has requests under way begins no more: what
// comes stays in its inbox until one has ended. A thread that has none takes
// its next request whatever the others have, so the server never stands
// still, and nobody waits where the requests are not what fills the memory
// (a booted app, a cache in statics): they have to have a quarter of the
// limit themselves.
//
// A request that has just begun has nothing yet, and a hundred of them can
// begin in the same millisecond. So each is counted with what requests came
// to lately until it has more itself.
//
// Each thread tells what it has when that changed by a mebibyte, so the
// threads share a line of memory only as often as they get chunks.
#include <stdatomic.h>
#include <stdlib.h>
#include <time.h>
#include <php.h>

#include "_cgo_export.h"
#include "total_memory.h"
#include "own.h"

#define STEP (1 << 20)
#define WARN_EVERY 60   // seconds
#define FIRST (8 << 20)   // what a request is taken for before any has ended

static int64_t mark;   // written before the threads start
static _Atomic int64_t all_have, all_held;
static _Atomic int64_t lately = FIRST;   // what the threads expect of a request, for one that starts
static _Atomic int64_t warned;   // CLOCK_MONOTONIC in seconds, 0 for never

static __thread int64_t told_has, told_held;   // of this thread, in the sums above
static __thread int64_t expected = -1;         // of a request of this thread: the average of late

void cairo_total_memory_limit(int64_t bytes)
{
	mark = bytes;
}

void cairo_total_memory_tell(int64_t has, int64_t held)
{
	int64_t more = has - told_has, more_held = held - told_held;
	if (mark == 0 || (llabs(more) < STEP && llabs(more_held) < STEP && has != 0)) {
		return;
	}
	atomic_fetch_add_explicit(&all_have, more, memory_order_relaxed);
	atomic_fetch_add_explicit(&all_held, more_held, memory_order_relaxed);
	told_has = has;
	told_held = held;
}

int64_t cairo_total_memory_expected(void)
{
	if (expected < 0) {
		expected = atomic_load_explicit(&lately, memory_order_relaxed);
	}
	return expected;
}

void cairo_total_memory_ended(int64_t most)
{
	expected += (most - expected) / 8;
	int64_t told = atomic_load_explicit(&lately, memory_order_relaxed);
	if (llabs(expected - told) > told / 4) {
		atomic_store_explicit(&lately, expected, memory_order_relaxed);
	}
}

static void warn(int64_t have)
{
	struct timespec now;
	clock_gettime(CLOCK_MONOTONIC, &now);
	int64_t last = atomic_load_explicit(&warned, memory_order_relaxed);
	if (last != 0 && now.tv_sec - last < WARN_EVERY) {
		return;
	}
	if (atomic_compare_exchange_strong(&warned, &last, now.tv_sec)) {
		goMemoryFull(have, mark);
	}
}

bool cairo_total_memory_full(void)
{
	if (mark == 0) {
		return false;
	}
	int64_t have = atomic_load_explicit(&all_have, memory_order_relaxed), next = cairo_total_memory_expected();
	if (have + next < mark || atomic_load_explicit(&all_held, memory_order_relaxed) + next < mark / 4) {
		return false;
	}
	warn(have);
	return true;
}
