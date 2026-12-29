// The strings of PHP's that Go writes to its clients. See lend.h.

#include <linux/futex.h>
#include <string.h>
#include <sys/syscall.h>
#include <unistd.h>

#include <php.h>

#include "cairo.h"
#include "extension.h"
#include "lend.h"
#include "loop.h"
#include "outbox.h"
#include "own.h"

// From this size on a body is lent. Below it the copy costs less than what
// goes with a loan: a flush of the answer's head, and the string's way back.
#define LEND_MIN (16 << 10)

// What a thread has lent at once, at most: this much, and an eighth of its
// memory_limit. PHP makes its next strings beside those that Go has, and gives
// a chunk of its memory (2 MiB) that it needed for them back to the system
// each time: with 3 MiB, a page that makes 1 MiB for each request was answered
// 31% less often than with a copy. And a string that Go has counts against
// memory_limit, so many answers at once could end a request that has done
// nothing wrong.
#define LENT_MAX (2 << 20)

REQUEST_LIST(str_slot, lent);        // by their place, empty where Go gave one back
REQUEST_LIST(uint32_t, vacant);      // the empty places
REQUEST_PTR(uint32_t, out);          // the strings that Go has
REQUEST_PTR(size_t, out_bytes);
REQUEST_FLAG(ended);

// What came back for a thread, and whether the thread waits for more.
static struct {
	_Alignas(64) cairo_msg *queue;
	int32_t waits;
} back[CAIRO_MAX_THREADS];

void cairo_lend_back(cairo_msg *m)
{
	int tid = m->tid;
	// The thread writes waits and then reads the queue: one of the two sees
	// the other. m is the thread's from here on.
	cairo_queue_push(&back[tid].queue, m);
	if (__atomic_load_n(&back[tid].waits, __ATOMIC_SEQ_CST) != 0
		&& __atomic_exchange_n(&back[tid].waits, 0, __ATOMIC_SEQ_CST) != 0) {
		syscall(SYS_futex, &back[tid].waits, FUTEX_WAKE_PRIVATE, 1, NULL, NULL, 0);
	}
}

void cairo_lend_collect(void)
{
	if (out == 0) {
		return;
	}
	cairo_msg *m = cairo_queue_take(&back[cairo_thread_id()].queue);
	while (m != NULL) {
		cairo_msg *next = m->next;
		cairo_lent l;
		memcpy(&l, m->data, sizeof(l));
		out--;
		out_bytes -= m->blen;
		str_drop(&list_at(&lent, l.place));
		list_push(&vacant, l.place);   // has the room: lend() saw to it
		cairo_msg_end(m);
		m = next;
	}
}

void cairo_lend_end(void)
{
	ended = true;
	int32_t *waits = &back[MAX(cairo_thread_id(), 0)].waits;
	for (cairo_lend_collect(); out > 0; cairo_lend_collect()) {
		__atomic_store_n(waits, 1, __ATOMIC_SEQ_CST);
		if (__atomic_load_n(&back[cairo_thread_id()].queue, __ATOMIC_SEQ_CST) == NULL) {
			syscall(SYS_futex, waits, FUTEX_WAIT_PRIVATE, 1, NULL, NULL, 0);
		}
		__atomic_store_n(waits, 0, __ATOMIC_SEQ_CST);
	}
	list_drop(&lent);
	list_drop(&vacant);
}

// Whether body is lent. Not an interned string, which has no count: the end
// of the PHP request frees it whoever reads it. And not where a PHP request
// is the request's own, which would wait for its client to end.
static bool lends(const zend_string *body)
{
	size_t len = ZSTR_LEN(body);
	if (len < LEND_MIN || len > LENT_MAX || ZSTR_IS_INTERNED(body) || ended || cairo_request_is_php()) {
		return false;
	}
	cairo_lend_collect();
	size_t most = LENT_MAX;
	if (PG(memory_limit) > 0 && (size_t)PG(memory_limit) / 8 < most) {
		most = (size_t)PG(memory_limit) / 8;
	}
	return len <= most - MIN(out_bytes, most);
}

// Makes an empty place for one more string, so that lending it needs no
// memory and cannot fail.
static void make_room(void)
{
	if (list_count(&vacant) > 0) {
		return;
	}
	list_reserve(&vacant, (size_t)list_count(&lent) + 1);   // for every place there is
	list_push(&lent, (str_slot){0});
	list_push(&vacant, list_count(&lent) - 1);
}

int cairo_answer_str(int64_t id, const char *meta, size_t n, zend_string *body)
{
	int tid = cairo_thread_id();
	if (tid < 0 || n > INT32_MAX || !lends(body)) {
		return cairo_answer(id, meta, n, ZSTR_VAL(body), ZSTR_LEN(body));
	}
	make_room();
	OWN_LIBC_TAILED(cairo_msg, m);
	if (!libc_tailed_new(m, sizeof(cairo_lent) + n)) {
		return -1;
	}
	cairo_lent l;
	memset(&l, 0, sizeof(l));
	l.at = ZSTR_VAL(body);
	l.place = list_pop(&vacant);
	str_share(&list_at(&lent, l.place), body);
	out++;
	out_bytes += ZSTR_LEN(body);
	libc_tailed_set(m, id, id);
	libc_tailed_set(m, tid, tid);
	libc_tailed_set(m, kind, CAIRO_MSG_LENT);
	libc_tailed_set(m, len, (uint32_t)n);
	libc_tailed_set(m, blen, (uint32_t)ZSTR_LEN(body));
	libc_tailed_write(m, data, 0, (const char *)&l, sizeof(l));
	libc_tailed_write(m, data, sizeof(l), meta, n);
	cairo_outbox_answer(tid, libc_tailed_give(m));
	return 0;
}
