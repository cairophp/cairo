// What the PHP threads have for Go. See outbox.h.

#include <errno.h>
#include <stdlib.h>
#include <string.h>
#include <sys/eventfd.h>
#include <unistd.h>

#include "extension.h"
#include "loop.h"
#include "outbox.h"
#include "own.h"

// Each on a cache line of its own: threads that answer at the same time
// write to none in common.
typedef struct {
	_Alignas(64) cairo_msg *queue;
	int32_t waited;   // 1 while the collecting goroutine waits on fd
	int fd;
} outbox;

static outbox outboxes[CAIRO_OUTBOXES];
static bool opened;   // before the first PHP thread starts

int cairo_outbox_of(int tid)
{
	return tid % CAIRO_OUTBOXES;
}

int cairo_outbox_open(int box)
{
	opened = true;
	return outboxes[box].fd = eventfd(0, EFD_NONBLOCK | EFD_CLOEXEC);
}

// A thread queues its message and then reads waited; Go writes waited and
// then reads the queue: one of the two sees the other.
static void wake(outbox *o)
{
	uint64_t one = 1;
	while (write(o->fd, &one, sizeof(one)) < 0 && errno == EINTR) {
	}
}

static void push(cairo_msg *m)
{
	outbox *o = &outboxes[cairo_outbox_of(m->tid)];
	cairo_queue_push(&o->queue, m);   // m is Go's from here on
	if (__atomic_load_n(&o->waited, __ATOMIC_SEQ_CST) != 0 && __atomic_exchange_n(&o->waited, 0, __ATOMIC_SEQ_CST) != 0) {
		wake(o);
	}
}

cairo_msg *cairo_outbox_take(int box)
{
	return cairo_queue_take(&outboxes[box].queue);
}

int cairo_outbox_wait(int box)
{
	outbox *o = &outboxes[box];
	__atomic_store_n(&o->waited, 1, __ATOMIC_SEQ_CST);
	if (__atomic_load_n(&o->queue, __ATOMIC_SEQ_CST) == NULL) {
		return 1;
	}
	__atomic_store_n(&o->waited, 0, __ATOMIC_SEQ_CST);
	return 0;
}

const void *cairo_outbox_queue(int box)
{
	return &outboxes[box].queue;
}

// The place is waited itself: while it is 0, no thread writes the
// descriptor, and whoever made it 0 takes what is queued.
int cairo_outbox_look(int box)
{
	int32_t asleep = 1;
	return __atomic_compare_exchange_n(&outboxes[box].waited, &asleep, 0, 0, __ATOMIC_SEQ_CST, __ATOMIC_SEQ_CST);
}

void cairo_outbox_looked(int box)
{
	if (!cairo_outbox_wait(box)) {
		wake(&outboxes[box]);
	}
}

static cairo_msg *given(cairo_msg *m)
{
	return m;
}
// unsafe: a message that its maker gave to a queue (libc_tailed_give()) is
// its receiver's to free, once: the callers have it from a queue.
MAKES_LIBC(given);

void cairo_msg_end(cairo_msg *m)
{
	OWN_LIBC(cairo_msg, gone);
	libc_new(gone, given, m);
}

void cairo_msg_free(cairo_msg *list)
{
	while (list != NULL) {
		cairo_msg *next = list->next;
		cairo_msg_end(list);
		list = next;
	}
}

void cairo_outbox_answer(int tid, cairo_msg *m)
{
	cairo_loop_answered(tid);
	push(m);
}

int cairo_answer(int64_t id, const char *meta, size_t n, const char *body, size_t bn)
{
	int tid = cairo_thread_id();
	if (tid < 0) {
		return 0;   // the declare phase takes no calls
	}
	OWN_LIBC_TAILED(cairo_msg, m);
	if (n > INT32_MAX || bn > INT32_MAX || !libc_tailed_new(m, n + bn)) {
		return -1;
	}
	libc_tailed_set(m, id, id);
	libc_tailed_set(m, tid, tid);
	libc_tailed_set(m, kind, CAIRO_MSG_ANSWER);
	libc_tailed_set(m, len, (uint32_t)n);
	libc_tailed_set(m, blen, (uint32_t)bn);
	libc_tailed_write(m, data, 0, meta, n);
	libc_tailed_write(m, data, n, body, bn);
	cairo_outbox_answer(tid, libc_tailed_give(m));
	return 0;
}

// A message of the thread about itself.
static void tell(int tid, int kind, int64_t id)
{
	OWN_LIBC_TAILED(cairo_msg, m);
	if (!libc_tailed_new(m, 0)) {
		abort();   // Go would wait for this thread for ever
	}
	libc_tailed_set(m, id, id);
	libc_tailed_set(m, tid, tid);
	libc_tailed_set(m, kind, kind);
	push(libc_tailed_give(m));
}

void cairo_outbox_ready(int tid)
{
	if (!opened) {
		return;   // the command line: Go collects nothing
	}
	tell(tid, CAIRO_MSG_READY, 0);
}

void cairo_outbox_exit(int tid, int status)
{
	tell(tid, CAIRO_MSG_EXIT, status);
}
