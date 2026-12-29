#ifndef CAIRO_ISOLATED_H
#define CAIRO_ISOLATED_H

#include <stddef.h>
#include <stdint.h>

#include "queue.h"

// The request threads of isolated mode (and classic mode) and the requests
// that wait for one, in one queue that the threads read themselves: a thread
// whose request is over takes the next one in the same call, without a
// trip through Go (isolated.go). The threads are counted by pool slot, as Go
// counts them: a slot is the place of one thread, which recycling and reloads
// hand from an old thread to its replacement.

// Before the PHP threads start: n slots, all free, and no thread in any; 0
// in fiber mode. Returns -1 when there is no memory for them.
int cairo_isolated_start(int n);

// Thread tid runs requests for slot (a spare thread is in the slot it is to
// take). -1 for a thread outside the request pool.
void cairo_isolated_place(int tid, int slot);

// A request for a free thread: returns the slot that is now the request's,
// for the caller to queue it to that slot's thread; or -1 when no slot is
// free and the request's id waits in the queue, with the number ref that the
// caller knows it by, until a thread takes it (goIsolatedTake, which copies
// its event then) or the caller takes it out; or -2 when there is no memory
// for it.
int cairo_isolated_dispatch(int64_t id, int32_t ref);

// Takes request id out of the queue, wherever it is in it: its caller gave
// it up. Returns 1 when it was there, and no thread will take it; 0 when a
// thread has it, or is being given it just now.
int cairo_isolated_remove(int64_t id);

// The request that held slot is over, whichever it was: the slot takes the
// next request that waits, or else is free. Go knows that the thread that
// held it ended, or the request never reached it.
void cairo_isolated_release(int slot);

// Which request a slot takes next: the one that has waited longest, and
// once that one has waited more than newest_after_ns, the newest (0: always
// the oldest). Under overload the oldest is the one closest to its client's
// own timeout. Every oldest_every-th turn is the oldest's then, but for one
// turn for each request that was taken out of the queue meanwhile, left_most
// at most (why: overload.go, which has the numbers). Before the PHP threads
// start.
void cairo_isolated_policy(int64_t newest_after_ns, int oldest_every, int left_most);

// At most n of the slots run a request at a time (App::maxRunning(); 0, or
// a number that is no less than the slots: all of them). A request waits
// in the queue while n run, although a slot is free. A slot whose thread
// sleeps with its request does not count, so what n bounds is the threads
// that compute: a thread that wakes goes on at once, whatever runs then.
// After cairo_isolated_start(), before the PHP threads start.
void cairo_isolated_limit(int n);

// The calling thread has taken request id out of its loop, and is about to
// sleep, and is awake again: a thread that sleeps while its slot's request
// is its own gives its place among the slots that run to a request that
// waits (which it hands to its thread before it sleeps), and counts again
// from when it wakes.
void cairo_isolated_began(int64_t id);
void cairo_isolated_asleep(int tid);
void cairo_isolated_awake(void);

// Request id of thread tid is over: what its PHP runs after the answer
// (deferred work, afterRequest(), what follows fastcgi_finish_request()) has
// run too. In the request pool its slot takes the next request, unless the
// slot holds another request by now. Not at the answer: a request given to
// the thread then would wait behind that code, out of the queue, where
// maxQueueWait and the other threads cannot reach it.
void cairo_isolated_over(int tid, int64_t id);

// Request id is over for slot, whose thread ended before its PHP could say
// so (a fatal error or exit() after the answer, or before it): the slot
// takes the next request, unless it holds another request by now. By the
// slot and not by the thread: Go calls this after the thread has ended,
// when its number may be another thread's.
void cairo_isolated_ended(int slot, int64_t id);

#endif
