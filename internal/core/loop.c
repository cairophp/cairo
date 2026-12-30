// The loop of a PHP thread, where it comes back between fibers: it wakes the
// fibers whose sockets are ready, takes the events Go queued for it and,
// with none and no fiber to run, sleeps, all without a call into Go. See
// loop.h.

#include <linux/futex.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <sys/syscall.h>
#include <time.h>
#include <unistd.h>

#include <php.h>
#include <zend_exceptions.h>

#include "cserve.h"
#include "extension.h"
#include "lend.h"
#include "loop.h"
#include "fibers.h"
#include "isolated.h"
#include "offload.h"
#include "parked.h"
#include "sync_semaphore.h"
#include "sockets.h"
#include "wire.h"
#include "_cgo_export.h"
#include "request_memory.h"
#include "own.h"

static _Alignas(64) cairo_mailbox boxes[CAIRO_MAX_THREADS];
static int32_t probed;
static int64_t look_ns;   // written once, before the PHP threads start

cairo_mailbox *cairo_mailbox_of(int tid)
{
	return &boxes[tid];
}

void cairo_loop_probe(void)
{
	__atomic_store_n(&probed, 1, __ATOMIC_SEQ_CST);
}

void cairo_loop_look(int64_t ns)
{
	look_ns = ns;
}

static long futex(int32_t *word, int op, int32_t val, const struct timespec *timeout)
{
	return syscall(SYS_futex, word, op, val, timeout, NULL, 0);
}

// Each mailbox has one message of its own, with room for a short event, as
// the result of most operations is one. An operation and its result pass
// between two threads, and a message that one of them allocates and the
// other frees was a tenth of what a call cost with both awake. A sender of
// a short event takes the mailbox's message when nobody has it (lent), the
// thread gives it back once it has read the event, and every other event
// has memory of the allocator's, as before.
//
// The message is known by its address and nothing else. It is static
// memory, so no block of the allocator's can be taken for it, whatever its
// kind and length say, and its room is the one declared here: a sender
// writes SHORT_EVENT bytes at most into it, and only after it took the
// message with an exchange, so no two write into it. Handing it to free()
// is an error that the allocator ends the process for: event_done() is
// where an event of the inbox comes to its end, and cairo_inbox_drain(),
// the other place that one comes to, takes it out.
// Before the next sender has it, what it held is wiped: nothing of a
// request stays in it past its reading.
typedef union {
	cairo_msg m;
	char room[256];
} own_event;

enum { SHORT_EVENT = sizeof(own_event) - sizeof(cairo_msg) };

static _Alignas(64) own_event owns[CAIRO_MAX_THREADS];

// Bytes of a caller's, which an event is made of.
typedef struct {
	const char *at;
	size_t n;
} piece;

// Queues for thread tid the event of kind that is head and, behind it, tail.
// -1 when it is longer than a message can say, or there is no memory for it.
static zend_always_inline int queue_event(int tid, int kind, int64_t id, piece head, piece tail)
{
	const char *data = head.at;
	size_t n = head.n, tn = tail.n;
	if (n > INT32_MAX || tn > INT32_MAX - n) {
		return -1;
	}
	if (kind == CAIRO_EVENT && n + tn <= SHORT_EVENT && __atomic_load_n(&boxes[tid].lent, __ATOMIC_RELAXED) == 0
		&& __atomic_exchange_n(&boxes[tid].lent, 1, __ATOMIC_SEQ_CST) == 0) {
		// The mailbox's own message, which no owner has: lent says whose it
		// is, and its room is SHORT_EVENT bytes, which the event fits.
		cairo_msg *own = &owns[tid].m;
		own->id = id;
		own->kind = kind;
		own->len = (uint32_t)(n + tn);
		own->blen = 0;
		if (n > 0) {
			memcpy(own->data, data, n);
		}
		if (tn > 0) {
			memcpy(own->data + n, tail.at, tn);
		}
		cairo_inbox_queue(tid, own);
		return 0;
	}
	OWN_LIBC_TAILED(cairo_msg, m);
	if (!libc_tailed_new(m, n + tn)) {
		return -1;
	}
	libc_tailed_set(m, id, id);
	libc_tailed_set(m, kind, kind);
	libc_tailed_set(m, len, (uint32_t)(n + tn));
	libc_tailed_write(m, data, 0, data, n);
	libc_tailed_write(m, data, n, tail.at, tn);
	cairo_inbox_queue(tid, libc_tailed_give(m));
	return 0;
}

// The thread tid has read m, or will not: the mailbox's own message is its
// senders' again, and any other is freed.
static void event_done(int tid, cairo_msg *m)
{
	if (m != &owns[tid].m) {
		cairo_msg_end(m);
		return;
	}
	memset(m->data, 0, m->len);
	__atomic_store_n(&boxes[tid].lent, 0, __ATOMIC_SEQ_CST);
}

void cairo_loop_call_done(int tid, cairo_msg *m)
{
	event_done(tid, m);
}

int cairo_inbox_push(int tid, int kind, int64_t id, const char *data, size_t n)
{
	return queue_event(tid, kind, id, (piece){data, n}, (piece){NULL, 0});
}

int cairo_inbox_call(int tid, int64_t id, const char *data, size_t n, const char *tail, size_t tn)
{
	return queue_event(tid, CAIRO_EVENT_CALL, id, (piece){data, n}, (piece){tail, tn});
}

int cairo_inbox_lend(int tid, int64_t id, const char *data, size_t n, const char *tail, size_t tn)
{
	OWN_LIBC_TAILED(cairo_msg, m);
	if (n > INT32_MAX || tn > INT32_MAX || !libc_tailed_new(m, n + sizeof(tail))) {
		return -1;
	}
	libc_tailed_set(m, id, id);
	libc_tailed_set(m, kind, CAIRO_EVENT_CALL);
	libc_tailed_set(m, len, (uint32_t)n);
	libc_tailed_set(m, blen, (uint32_t)tn);
	libc_tailed_write(m, data, 0, data, n);
	libc_tailed_write(m, data, n, (const char *)&tail, sizeof(tail));
	cairo_inbox_queue(tid, libc_tailed_give(m));
	return 0;
}

// Decodes event m, whose body its sender may have kept (cairo_inbox_lend()).
static int decode_event(const cairo_msg *m, zval *out)
{
	const char *tail = NULL;
	if (m->blen > 0) {
		memcpy(&tail, m->data + m->len, sizeof(tail));
	}
	return cairo_wire_decode_event(m->data, m->len, tail, m->blen, out);
}

void cairo_inbox_queue(int tid, cairo_msg *m)
{
	cairo_mailbox *box = &boxes[tid];
	m->tid = tid;
	cairo_queue_push(&box->inbox, m);
	__atomic_fetch_add(&box->pushed, 1, __ATOMIC_RELAXED);
	// The sender queues its event and then reads asleep; the thread writes
	// asleep and then reads the queue (nap): one of the two sees the other.
	if (__atomic_load_n(&box->asleep, __ATOMIC_SEQ_CST) == 0) {
		return;
	}
	switch (__atomic_exchange_n(&box->asleep, 0, __ATOMIC_SEQ_CST)) {
	case 1:
		futex(&box->asleep, FUTEX_WAKE_PRIVATE, 1, NULL);
		break;
	case 2:
		cairo_sockets_wake(__atomic_load_n(&box->waker, __ATOMIC_SEQ_CST));
		break;
	}
}

cairo_msg *cairo_inbox_drain(int tid)
{
	cairo_mailbox *box = &boxes[tid];
	cairo_msg *list = box->next, *rest = cairo_queue_take(&box->inbox);
	box->next = NULL;
	cairo_msg **end = &list;
	while (*end != NULL) {
		end = &(*end)->next;
	}
	*end = rest;
	int64_t n = 0;
	for (cairo_msg **at = &list, *m; (m = *at) != NULL; n++) {
		// The caller frees the list: the mailbox's own message is not on it.
		if (m == &owns[tid].m) {
			*at = m->next;
			event_done(tid, m);
		} else {
			at = &m->next;
		}
	}
	__atomic_store_n(&box->took, box->took + n, __ATOMIC_RELAXED);
	return list;
}

// Classic mode: the PHP request has its request, and the calls that come
// after it are the next PHP request's (cairo_hold_calls()).
static __thread bool holding;

// The thread's next event that is for the request it holds, or NULL. The
// calls it passes stay in next, in their order, and so does the thread's end:
// the PHP request that would learn of it here ends with its request.
static cairo_msg *take_held(cairo_mailbox *box)
{
	cairo_msg **end = &box->next;
	while (*end != NULL) {
		end = &(*end)->next;
	}
	*end = cairo_queue_take(&box->inbox);
	for (cairo_msg **at = &box->next; *at != NULL; at = &(*at)->next) {
		if ((*at)->kind != CAIRO_EVENT_CALL && (*at)->kind != CAIRO_EVENT_LEAVE) {
			cairo_msg *m = *at;
			*at = m->next;
			__atomic_store_n(&box->took, box->took + 1, __ATOMIC_RELAXED);
			return m;
		}
	}
	return NULL;
}

// cairo_hold_calls(): void
// The calls that come from now on stay in the inbox for the PHP request that
// follows this one on the thread (classic.h).
PHP_FUNCTION(cairo_hold_calls)
{
	ZEND_PARSE_PARAMETERS_NONE();
	holding = true;
}

bool cairo_request_is_php(void)
{
	return holding || cairo_cserving() != NULL;
}

// The thread's next event, or NULL.
static cairo_msg *take(cairo_mailbox *box)
{
	if (holding || cairo_request_memory_full()) {
		return take_held(box);
	}
	cairo_msg *m = box->next;
	if (m == NULL && (m = cairo_queue_take(&box->inbox)) == NULL) {
		return NULL;
	}
	box->next = m->next;
	__atomic_store_n(&box->took, box->took + 1, __ATOMIC_RELAXED);   // only this thread writes it
	return m;
}

// The thread's clock, which Go has too (tickOf() in clock.go: dispatch
// compares the two) and nobody sets: since when a thread runs is not told
// by the time of day, or a clock that is set forward has every thread
// running since long ago.
static int64_t mono_ns(void)
{
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (int64_t)ts.tv_sec * 1000000000 + ts.tv_nsec;
}

// look is what a thread does before it sleeps, when it gave Go an operation
// or an answer on its way here, or another PHP thread a job or its result:
// it watches its inbox for look_ns, and not past wait, and returns how long
// it did. Sleeping at once costs two wake-ups of threads where this costs
// none: Go takes over what it was given, and the answer of a short
// operation is there before the thread would have slept.
static int64_t look(cairo_mailbox *box, int64_t wait)
{
	int64_t limit = wait < 0 || wait > look_ns ? look_ns : wait;
	int64_t start = mono_ns(), spent = 0;
	while (spent < limit && __atomic_load_n(&box->inbox, __ATOMIC_SEQ_CST) == NULL) {
#if defined(__x86_64__) || defined(__i386__)
		__builtin_ia32_pause();
#elif defined(__aarch64__)
		__asm__ __volatile__("yield");
#endif
		spent = mono_ns() - start;
	}
	return spent;
}

#define MEMORY_LOOK (20 * 1000 * 1000LL)   // ns between two looks for memory

// nap is the thread asleep until an event is queued for it or a socket that
// one of its fibers waits on is ready, for wait nanoseconds at most (below
// 0: as long as it takes). Returns the event, or NULL: then the time is up
// or cairo_sockets_take() has the socket.
static cairo_msg *nap(cairo_mailbox *box, int64_t wait)
{
	// Calls that wait for memory (cairo_request_memory_full()) are not in the
	// inbox any more, and what another thread gives back wakes nobody.
	if (!holding && box->next != NULL && (wait < 0 || wait > MEMORY_LOOK)) {
		wait = MEMORY_LOOK;
	}
	__atomic_store_n(&box->since, 0, __ATOMIC_RELAXED);   // asleep in the eyes of dispatch
	int64_t until = wait > 0 ? mono_ns() + wait : 0;
	// With a socket to wait on the thread sleeps in its epoll, where a sender
	// wakes it with a write; with none on a futex, which costs both less.
	int sockets = cairo_sockets_armed() > 0;
	cairo_isolated_asleep((int)(box - boxes));
	for (;;) {
		__atomic_store_n(&box->asleep, sockets ? 2 : 1, __ATOMIC_SEQ_CST);
		int64_t left = wait > 0 ? until - mono_ns() : 1;
		if (left <= 0 || __atomic_load_n(&box->inbox, __ATOMIC_SEQ_CST) != NULL
			|| (sockets && cairo_sockets_wait(wait > 0 ? left : -1))) {
			__atomic_store_n(&box->asleep, 0, __ATOMIC_SEQ_CST);
			cairo_isolated_awake();
			return take(box);
		}
		if (!sockets) {
			struct timespec ts = {.tv_sec = left / 1000000000, .tv_nsec = left % 1000000000};
			// Returns at once when a sender took asleep off in the meantime.
			futex(&box->asleep, FUTEX_WAIT_PRIVATE, 1, wait > 0 ? &ts : NULL);
		}
	}
}

// What the fiber that runs had run when it last gave way, when requests are
// probed (cairo_loop_gave_way(), cairo_loop_went_on()): the stretch of PHP
// that a probe is told of is what its request computed between two waits,
// with time slices as without.
static __thread int64_t carried;

// Since when the fiber that runs has the thread; 0 while the thread is in
// its loop.
static int64_t fiber_began(const cairo_mailbox *box)
{
	int64_t since = __atomic_load_n(&box->since, __ATOMIC_RELAXED);
	int64_t fiber = __atomic_load_n(&box->fiber, __ATOMIC_RELAXED);
	return since == 0 || since > fiber ? since : fiber;
}

static int64_t fiber_ran(const cairo_mailbox *box, int64_t now)
{
	int64_t began = fiber_began(box);
	return began == 0 ? 0 : now - began;
}

// The stretch of ran nanoseconds that ends at now, for the probe: with what
// its fiber carried, it is that fiber's whole run.
static void stretch_ran(int tid, int64_t ran, int64_t now)
{
	if (carried != 0) {
		ran = carried + fiber_ran(&boxes[tid], now);
		carried = 0;
	}
	goRan(tid, (long long)ran);
}

// The thread is back at its loop at now, from a stretch of PHP unless it
// only just started. Returns what it handed over on its way (HANDED_*).
static int came_back(cairo_mailbox *box, int tid, int64_t now)
{
	__atomic_store_n(&box->kept, 0, __ATOMIC_RELAXED);
	if (box->since != 0) {   // only this thread writes since and stretch, and Go reads them as a hint
		int64_t ran = now - box->since;
		__atomic_store_n(&box->stretch, box->stretch + (ran - box->stretch) / 8, __ATOMIC_RELAXED);
		if (__atomic_load_n(&probed, __ATOMIC_SEQ_CST)) {
			stretch_ran(tid, ran, now);
		}
	}
	int handed = box->handed;   // only this thread reads and writes it, here and in its calls into Go
	box->handed = 0;
	return handed;
}

// Whether the thread has run no fiber since it left its loop: the first one
// it resumes began with the stretch, and its time is the mailbox's since.
static __thread bool fresh;

void cairo_loop_request_end(void)
{
	fresh = holding = false;
	carried = 0;
}

void cairo_loop_resumes(void)
{
	if (fresh) {
		fresh = 0;
		return;
	}
	int tid = cairo_thread_id();
	if (tid >= 0) {
		int64_t now = mono_ns();
		if (carried != 0) {   // the fiber that went on waits: its run is over
			stretch_ran(tid, 0, now);
		}
		__atomic_store_n(&boxes[tid].kept, 0, __ATOMIC_RELAXED);
		__atomic_store_n(&boxes[tid].fiber, now, __ATOMIC_RELAXED);
	}
}

void cairo_loop_begins(void)
{
	fresh = true;
	__atomic_store_n(&boxes[cairo_thread_id()].since, mono_ns(), __ATOMIC_RELAXED);
}

int64_t cairo_thread_runs_since(int tid)
{
	return tid < 0 || tid >= CAIRO_MAX_THREADS ? 0 : fiber_began(&boxes[tid]);
}

bool cairo_thread_went_on(int tid)
{
	return tid >= 0 && tid < CAIRO_MAX_THREADS && __atomic_load_n(&boxes[tid].kept, __ATOMIC_RELAXED) != 0;
}

int64_t cairo_fiber_ran(void)
{
	int tid = cairo_thread_id();
	return tid < 0 ? 0 : fiber_ran(&boxes[tid], mono_ns());
}

cairo_stretch cairo_loop_gave_way(void)
{
	cairo_stretch s = {0, 0};
	int tid = cairo_thread_id();
	if (tid < 0) {
		return s;
	}
	cairo_mailbox *box = &boxes[tid];
	s.since = box->kept != 0 ? box->kept : fiber_began(box);   // only this thread writes kept
	if (__atomic_load_n(&probed, __ATOMIC_SEQ_CST)) {
		s.ran = carried + fiber_ran(box, mono_ns());
		carried = 0;
	}
	return s;
}

void cairo_loop_went_on(int64_t request, cairo_stretch s)
{
	int tid = cairo_thread_id();
	if (tid < 0) {
		return;
	}
	// The thread visited its loop meanwhile, and since says so: kept is
	// what tells dispatch that one request has had the thread all along.
	__atomic_store_n(&boxes[tid].kept, s.since, __ATOMIC_RELAXED);
	if (s.ran != 0) {
		carried = s.ran;
		goTook(tid, (long long)request);   // the stretch that goes on is its request's
	}
}

// What the thread handed over since its last visit (handed in its mailbox).
// Go writes 1 there itself (submit).
#define HANDED_GO 1       // an operation or an answer for Go
#define HANDED_THREAD 2   // a job, or a job's result, for another PHP thread

// The looks for what another PHP thread sends back that caught nothing in a
// row, and how many of the next ones the thread leaves out for it. Go takes
// over what it is given within the look, whatever the operation; a job's
// result comes when the job is done, and a thread whose jobs take longer
// than the look would burn the look before every sleep (jobs of 50 µs: 5 to
// 12% more CPU). So a look that caught nothing leaves the next one out,
// then two, up to 16, and one that caught something looks again next time:
// a thread of long jobs looks for one hand-over in 17.
#define LOOKS_LEFT_OUT_AT_MOST 16
static __thread uint8_t missed, left_out;

// The tests' binary defines it (test/probe/look.go) to count, for the
// calling thread, the looks that were left out (0), caught nothing (1) and
// caught something (2); no other binary has it.
extern void cairo_look_test_seen(int what) __attribute__((weak));

static void seen(int what)
{
	if (UNEXPECTED(cairo_look_test_seen != NULL)) {
		cairo_look_test_seen(what);
	}
}

void cairo_loop_handed_thread(void)
{
	int tid = cairo_thread_id();
	if (tid >= 0) {
		boxes[tid].handed |= HANDED_THREAD;
	}
}

// Whether the thread looks before it sleeps, for what it handed over.
static bool looks(int handed)
{
	if (handed & HANDED_GO) {
		return true;
	}
	if (left_out > 0) {
		left_out--;
		seen(0);
		return false;
	}
	return true;
}

// The look that looks() allowed is over.
static void looked(int handed, bool caught)
{
	if (handed & HANDED_GO) {
		return;
	}
	seen(caught ? 2 : 1);
	if (caught) {
		missed = 0;
		return;
	}
	missed = missed == 0 ? 1 : missed * 2;
	if (missed > LOOKS_LEFT_OUT_AT_MOST) {
		missed = LOOKS_LEFT_OUT_AT_MOST;
	}
	left_out = missed;
}

void cairo_loop_answered(int tid)
{
	cairo_mailbox *box = &boxes[tid];
	box->handed |= HANDED_GO;
	if (box->since != 0 && __atomic_load_n(&probed, __ATOMIC_SEQ_CST)) {
		int64_t now = mono_ns();
		stretch_ran(tid, now - box->since, now);
	}
}

// Whether the kernel has a socket ready for the thread, asked without
// waiting. An idle thread with nothing queued does not ask: it is about to
// sleep in its epoll, which answers the same.
static int sockets_ready(cairo_mailbox *box, int64_t wait)
{
	return cairo_sockets_armed() > 0
		&& (wait == 0 || box->next != NULL || __atomic_load_n(&box->inbox, __ATOMIC_SEQ_CST) != NULL)
		&& cairo_sockets_wait(0);
}

// The thread's next event from Go: what is queued, or what comes within
// wait nanoseconds. NULL when a socket came first or the time is up. *now
// follows the clock.
static cairo_msg *next_msg(cairo_mailbox *box, int64_t wait, int handed, int64_t *now)
{
	cairo_msg *m = take(box);
	if (m == NULL && wait != 0 && handed && look_ns > 0 && looks(handed)) {
		int64_t spent = look(box, wait);
		*now += spent;
		if (wait > 0) {
			wait = wait > spent ? wait - spent : 0;
		}
		m = take(box);
		looked(handed, m != NULL);
	}
	if (m == NULL && wait != 0) {
		m = nap(box, wait);
		*now = mono_ns();
	}
	return m;
}

static __thread bool reached;

bool cairo_loop_reached(void)
{
	return reached;
}

// The thread has run server.php and come to its loop: Go may give it the
// requests of the thread it replaces (retire in supervise.go).
static void at_loop(int tid)
{
	if (!reached) {
		reached = true;
		cairo_outbox_ready(tid);
	}
}

// The thread took m out of its loop: dispatch and the probes learn of it.
static void took(cairo_mailbox *box, int tid, cairo_msg *m, int64_t now)
{
	__atomic_store_n(&box->since, now, __ATOMIC_RELAXED);
	if (m->kind == CAIRO_EVENT_CALL || m->kind == CAIRO_EVENT_JOB) {
		__atomic_store_n(&box->served, box->served + 1, __ATOMIC_RELAXED);
	}
	if (m->kind == CAIRO_EVENT_CALL) {
		cairo_isolated_began(m->id);
	}
	if (__atomic_load_n(&probed, __ATOMIC_SEQ_CST)) {
		goTook(tid, (long long)m->id);
	}
}

static bool seen_to(cairo_mailbox *box, int tid, const cairo_msg *m);

cairo_msg *cairo_loop_take_call(int tid)
{
	at_loop(tid);
	cairo_mailbox *box = &boxes[tid];
	int64_t now = mono_ns();
	int handed = came_back(box, tid, now);
	cairo_msg *m;
	for (;;) {
		while ((m = next_msg(box, -1, handed, &now)) == NULL) {
			handed = 0;
		}
		// A call whose client left while it waited here is not served,
		// as cairo_next_event() does not begin one. And what is neither a
		// call nor the thread's end was for a request that is over (its
		// client left, an operation it did not wait for has ended): the
		// runtime would drop it, and then serve the next call itself.
		if (!seen_to(box, tid, m) && (m->kind == CAIRO_EVENT_CALL || m->kind == CAIRO_EVENT_LEAVE)) {
			break;
		}
		event_done(tid, m);
		handed = 0;
	}
	if (m->kind == CAIRO_EVENT_LEAVE) {
		// Back where take() finds it first, as if it had not been taken.
		m->next = box->next;
		box->next = m;
		__atomic_store_n(&box->took, box->took - 1, __ATOMIC_RELAXED);
		__atomic_store_n(&box->since, now, __ATOMIC_RELAXED);
		return NULL;
	}
	took(box, tid, m, now);
	return m;
}

// An event that did not decode, or that the thread's memory_limit has no
// room for, fails what it was for and nothing else on the thread. A call is
// answered with nothing, which its server reports to its client as an error
// of the server's, and PHP gets no event. The fiber of an operation gets an
// event with an error in place of the result. FAILURE for an event that is
// nobody's.
static int fail_alone(const cairo_msg *m, int why, zval *event)
{
	const char *reason = why == CAIRO_WIRE_NO_ROOM
		? "cairo: an event does not fit in memory_limit" : "cairo: an event is malformed";
	int64_t io;
	if (m->kind == CAIRO_EVENT_CALL && cairo_answer(m->id, "", 0, NULL, 0) == 0) {
		cairo_isolated_over(cairo_thread_id(), m->id);   // no PHP of it runs
		php_log_err(reason);
		return SUCCESS;
	}
	if (m->kind == CAIRO_EVENT && cairo_wire_find_int(m->data, m->len, "io", &io) == SUCCESS) {
		php_log_err(reason);
		array_init_size(event, 3);
		add_assoc_string(event, "type", "io");
		add_assoc_long(event, "io", (zend_long)io);
		add_assoc_string(event, "error", reason);
		return SUCCESS;
	}
	return FAILURE;
}

// A call whose caller left while its event waited here is not begun: it is
// answered with nothing, for the goroutine that sees it through (abandon in
// gone.go), and PHP gets no event of it. Go is asked only while the thread
// has a call that is gone, so a thread with none pays one load for it.
static bool left_before(cairo_mailbox *box, int tid, const cairo_msg *m)
{
	if (m->kind != CAIRO_EVENT_CALL
		|| __atomic_load_n(&box->gone, __ATOMIC_RELAXED) == 0
		|| !goCallGone(tid, (long long)m->id)
		|| cairo_answer(m->id, "", 0, NULL, 0) != 0) {
		return false;
	}
	cairo_isolated_over(tid, m->id);   // over before it began
	return true;
}

// Whether m needs no PHP: a call that is gone, or Go's call for a shared
// lock, after which the fibers that got their permits are ready.
static bool seen_to(cairo_mailbox *box, int tid, const cairo_msg *m)
{
	if (m->kind == CAIRO_EVENT_LOCK) {
		cairo_semaphore_called(m->id);
		return true;
	}
	return left_before(box, tid, m);
}

// cairo_next_event(bool $idle, bool $turn = true): ?array
// The thread comes back to its loop. Returns the next event Go has for the
// thread (a request, a finished operation, shutdown), which Go encodes in
// internal/wire's format and wire.c turns into the array, or what another
// PHP thread has for it (an offload job or its result, offload.h); or null.
// A thread that is $idle (PHP has nothing to run) waits for an event when no
// fiber is ready either, until a socket that a fiber waits on is ready
// (sockets.h) or the next timer of a parked fiber at the latest. Each turn
// of the loop begins with a call that is its $turn: that one wakes the
// parked fibers whose time is up (parked.h) and asks the kernel which
// sockets are ready, whose fibers it wakes: all of them when PHP has more to
// run, else one a call, and then it returns no event with it. The turn's
// other calls only return what is there.
PHP_FUNCTION(cairo_next_event)
{
	bool idle, turn = 1;
	ZEND_PARSE_PARAMETERS_START(1, 2)
		Z_PARAM_BOOL(idle)
		Z_PARAM_OPTIONAL
		Z_PARAM_BOOL(turn)
	ZEND_PARSE_PARAMETERS_END();
	int tid = cairo_thread_id();
	if (tid < 0) {
		zend_throw_error(NULL, "cairo_next_event(): this thread has no events");
		RETURN_THROWS();
	}
	at_loop(tid);
	cairo_mailbox *box = &boxes[tid];
	int64_t now = mono_ns();
	int handed = came_back(box, tid, now);
	cairo_lend_collect();
	int64_t wait = turn ? cairo_parked_tick(now) : 0;
	if (turn && EG(active_fiber) == NULL) {
		int64_t trim = cairo_fibers_trim(now);
		if (trim >= 0 && (wait < 0 || trim < wait)) {
			wait = trim;
		}
		int64_t look = cairo_parked_look(now);
		if (look >= 0 && (wait < 0 || look < wait)) {
			wait = look;
		}
	}
	if (!idle || cairo_fibers_queued() > 0 || cairo_parked_behind()) {
		wait = 0;
	}
	// A thread with nothing else to run takes one socket a turn and no event
	// with it. The fiber that waited goes on before a new request begins:
	// with requests begun ahead of it, Laravel's dashboard ran 5 to 8%
	// slower. And one a turn keeps a stretch of PHP one fiber's, which is
	// what the blocking detector reads it as.
	int woke = cairo_sockets_take(!idle) || (turn && sockets_ready(box, wait) && cairo_sockets_take(!idle));
	cairo_msg *m = woke && idle ? NULL : next_msg(box, woke ? 0 : wait, handed, &now);
	while (m != NULL && seen_to(box, tid, m)) {
		event_done(tid, m);
		m = next_msg(box, 0, 0, &now);
	}
	if (m == NULL && !woke && !cairo_sockets_take(!idle)   // what ended the thread's sleep
		&& idle && cairo_fibers_queued() == 0) {
		cairo_parked_go_on();   // nothing else to run: a fiber that gave way goes on
	}
	fresh = m == NULL;   // PHP runs the fiber of an event before those that are ready
	if (m == NULL) {
		__atomic_store_n(&box->since, now, __ATOMIC_RELAXED);
		RETURN_NULL();
	}
	took(box, tid, m, now);
	int ok = m->kind == CAIRO_EVENT_JOB || m->kind == CAIRO_EVENT_DONE
		? cairo_offload_event(tid, m, return_value)
		: decode_event(m, return_value);
	if (ok != SUCCESS) {
		ok = fail_alone(m, ok, return_value);
	}
	event_done(tid, m);
	if (ok != SUCCESS) {
		zend_throw_exception(NULL, "cairo: malformed event", 0);
		RETURN_THROWS();
	}
}

// cairo_stuck(): bool
// Whether nothing on the calling thread can end a wait any more: no fiber
// is ready, no parked fiber has a time that comes and none waits on a
// socket. What Go still has to send does not count: the caller knows of that.
PHP_FUNCTION(cairo_stuck)
{
	ZEND_PARSE_PARAMETERS_NONE();
	RETURN_BOOL(cairo_parked_tick(mono_ns()) < 0 && cairo_fibers_queued() == 0 && cairo_sockets_armed() == 0);
}

int64_t cairo_wait_began(int64_t request)
{
	if (!__atomic_load_n(&probed, __ATOMIC_SEQ_CST)) {
		return 0;
	}
	return (int64_t)goWaitBegan(cairo_thread_id(), (long long)request);
}

void cairo_wait_ended(int64_t request, int kind, int64_t began)
{
	goWaitEnded(cairo_thread_id(), (long long)request, kind, (long long)began);
}
