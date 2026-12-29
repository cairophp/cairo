// The request threads of isolated mode and the queue of requests that wait
// for one. See isolated.h.

#include <pthread.h>
#include <stdbool.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#include "extension.h"
#include "isolated.h"
#include "loop.h"
#include "outbox.h"
#include "_cgo_export.h"
#include "own.h"

// All under mu. A slot is busy from the moment a request is given to it
// until that request is over; a free slot is in the ring, oldest first, and
// is never free while a request waits.
static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;
// The requests that wait are a linked hash map: a hash table by id whose
// entries are also in a list, oldest first. The list says which request runs
// next, from either end, and the table finds one by its id, so that a
// request whose caller gave it up is taken out at once, from wherever it is
// in the list: nothing that nobody waits for stays in the queue. By id and
// not by a pointer that Go would keep: an id that a thread took meanwhile is
// simply not found. The table doubles once there is an entry for each
// bucket and does not shrink: a pointer for each of the most requests that
// ever waited at once. The table owns the entries, each bucket its first
// and an entry the next of its bucket; the list's pointers are borrowed.
typedef struct waiting waiting;
LIBC_SLOT(waiting, waiting_slot);
struct waiting {
	waiting *prev, *next;          // the list
	waiting_slot chain;            // the next entry of its bucket
	int64_t id;
	int64_t at;                    // since when it waits
	int32_t ref;                   // Go's number for the request
};
static waiting *head, *tail;
static LIBC_MEM(waiting_slot) buckets;   // a power of two of them, or none
static size_t nwaiting;
static int64_t newest_after;      // cairo_isolated_policy(), and the next two
static int oldest_every, left_most;
static int turns;                 // since the oldest's last one, while the newest goes first
static int left;                  // the requests that left and have not taken a turn from the oldest yet
static LIBC_MEM(int) ring;        // the free slots, first in, first out
static int nslots, first, nfree;
static LIBC_MEM(bool) busy;
// The request each busy slot holds: only that request's end frees it, so a
// request that ends late (or twice) never frees the slot under the next one.
static LIBC_MEM(int64_t) holder;
// Written before the thread runs (Go starts it after), read by the thread.
static int slot_of[CAIRO_MAX_THREADS];
// cairo_isolated_limit(): with a limit, a request is given to a free slot
// only while fewer than limit slots run. A slot runs from when it is given a
// request until that request is over, but for the time its thread sleeps
// with the request (it waits for a database, a timer): that thread says so
// and its place is another request's meanwhile. Under mu.
static int limit, running;
// The request this thread has begun and not ended, and whether the thread
// has given its place away for its sleep. A slot is two threads' for a
// while (the one that is replaced and the one that replaces it), so a
// thread counts for its slot only while the slot's request is its own.
static __thread int64_t serving;
static __thread bool gave;

static size_t bucket_of(int64_t id, size_t n)
{
	return (size_t)(((uint64_t)id * 0x9E3779B97F4A7C15ull) >> 32) & (n - 1);
}

// The owner `entry` takes the entry of slot `at` out of the table: the rest
// of its bucket moves up.
#define taken_from(entry, at) \
	do { \
		waiting_slot *from_ = (at); \
		libc_take(entry, *from_); \
		libc_move(*from_, libc_at(entry).chain); \
	} while (0)

// Makes room in the table for one more entry: twice the buckets once there
// is an entry for each. With mu held. Returns false when there is no memory.
static bool table_room(void)
{
	size_t had = libc_mem_count(buckets);
	if (nwaiting < had) {
		return true;
	}
	size_t n = had ? had * 2 : 256;
	OWN_LIBC_MEM(waiting_slot, grown);
	if (!libc_mem_new(grown, n)) {
		return had > 0;   // the chains get longer, nothing is lost
	}
	for (size_t b = 0; b < had; b++) {
		waiting_slot *from = &libc_mem_at(buckets, b);
		while (libc_in(*from) != NULL) {
			OWN_LIBC_ONE(waiting, w);
			taken_from(w, from);
			waiting_slot *to = &libc_mem_at(grown, bucket_of(libc_at(w).id, n));
			libc_move(libc_at(w).chain, *to);
			libc_keep(*to, w);
		}
	}
	libc_mem_move(buckets, grown);
	return true;
}

// With mu held.
static void list_unlink(waiting *w)
{
	// Asked by the ends, not by w's own pointers: the list then names w
	// nowhere, whatever those hold.
	if (head == w) {
		head = w->next;
	} else {
		w->prev->next = w->next;
	}
	if (tail == w) {
		tail = w->prev;
	} else {
		w->next->prev = w->prev;
	}
}

// Takes w out of the list and returns the slot of the table that holds it,
// for its caller to take it from at once (taken_from()). With mu held.
static waiting_slot *unlisted(waiting *w)
{
	waiting_slot *p = &libc_mem_at(buckets, bucket_of(w->id, libc_mem_count(buckets)));
	while (libc_in(*p) != w) {
		p = &libc_in(*p)->chain;
	}
	list_unlink(w);
	nwaiting--;
	return p;
}

// Frees the entries of an engine before this one in the process, and the
// table. With mu held.
static void queue_end(void)
{
	for (size_t b = 0; b < libc_mem_count(buckets); b++) {
		waiting_slot *from = &libc_mem_at(buckets, b);
		while (libc_in(*from) != NULL) {
			OWN_LIBC_ONE(waiting, w);
			taken_from(w, from);
		}
	}
	libc_mem_drop(buckets);
	head = NULL;
	tail = NULL;
	nwaiting = 0;
}

int cairo_isolated_start(int n)
{
	size_t slots = n > 0 ? (size_t)n : 0;
	pthread_mutex_lock(&mu);
	queue_end();
	bool made = libc_mem_new(ring, slots);
	made = libc_mem_new(busy, slots) && made;
	made = libc_mem_new(holder, slots) && made;
	int failed = !made;
	nslots = failed ? 0 : (int)slots;
	first = 0;
	nfree = nslots;
	limit = 0;
	running = 0;
	turns = 0;
	left = 0;
	for (int i = 0; i < nslots; i++) {
		libc_mem_at(ring, i) = i;
	}
	pthread_mutex_unlock(&mu);
	for (int i = 0; i < CAIRO_MAX_THREADS; i++) {
		slot_of[i] = -1;
	}
	return failed ? -1 : 0;
}

void cairo_isolated_policy(int64_t newest_after_ns, int every, int most)
{
	pthread_mutex_lock(&mu);
	newest_after = newest_after_ns;
	oldest_every = every;
	left_most = most;
	pthread_mutex_unlock(&mu);
}

void cairo_isolated_limit(int n)
{
	pthread_mutex_lock(&mu);
	limit = n > 0 && n < nslots ? n : 0;
	pthread_mutex_unlock(&mu);
}

static int64_t now_ns(void)
{
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (int64_t)ts.tv_sec * 1000000000 + ts.tv_nsec;
}

// Whether the next turn is the newest request's: once the oldest has waited
// past newest_after, but for the oldest's share of the turns. The same as
// gate.next() in overload.go. With mu held and a request in the list.
static bool newest_goes(void)
{
	if (newest_after <= 0 || now_ns() - head->at <= newest_after) {
		return false;
	}
	if (++turns < oldest_every) {
		return true;
	}
	turns = 0;
	if (left > 0) {
		left--;
		return true;
	}
	return false;
}

// Takes the request that is to run next out of the list. Returns the slot
// of the table that holds it, for its caller to take it from at once, or
// NULL when none waits. With mu held.
static waiting_slot *next_waiting(void)
{
	return head == NULL ? NULL : unlisted(newest_goes() ? tail : head);
}

int cairo_isolated_remove(int64_t id)
{
	OWN_LIBC_ONE(waiting, gone);   // freed once mu is let go of
	bool found = false;
	pthread_mutex_lock(&mu);
	size_t n = libc_mem_count(buckets);
	waiting *w = n ? libc_in(libc_mem_at(buckets, bucket_of(id, n))) : NULL;
	while (w != NULL && w->id != id) {
		w = libc_in(w->chain);
	}
	if (w != NULL) {
		taken_from(gone, unlisted(w));
		found = true;
		if (left < left_most) {
			left++;
		}
	}
	pthread_mutex_unlock(&mu);
	return found;
}

void cairo_isolated_place(int tid, int slot)
{
	slot_of[tid] = slot;
}

// Whether a free slot may be given a request now. With mu held.
static bool may_take(void)
{
	return nfree > 0 && (limit == 0 || running < limit);
}

// Takes the free slot that has been free the longest. With a limit most
// slots are free most of the time, and the one that was free last is taken:
// its thread ran a moment ago. With mu held.
static int take_slot(int64_t id)
{
	int s;
	if (limit > 0) {
		s = libc_mem_at(ring, (first + nfree - 1) % nslots);
		running++;
	} else {
		s = libc_mem_at(ring, first);
		first = (first + 1) % nslots;
	}
	nfree--;
	libc_mem_at(busy, s) = true;
	libc_mem_at(holder, s) = id;
	return s;
}

int cairo_isolated_dispatch(int64_t id, int32_t ref)
{
	pthread_mutex_lock(&mu);
	if (may_take()) {
		int s = take_slot(id);
		pthread_mutex_unlock(&mu);
		return s;
	}
	pthread_mutex_unlock(&mu);
	OWN_LIBC_ONE(waiting, made);   // the id alone: Go keeps the event
	if (!libc_one(made)) {
		return -2;
	}
	waiting *m = &libc_at(made);
	m->id = id;
	m->ref = ref;
	m->at = now_ns();
	pthread_mutex_lock(&mu);
	if (may_take()) {   // a slot came free meanwhile
		int s = take_slot(id);
		pthread_mutex_unlock(&mu);
		return s;
	}
	if (!table_room()) {
		pthread_mutex_unlock(&mu);
		return -2;
	}
	waiting_slot *bucket = &libc_mem_at(buckets, bucket_of(id, libc_mem_count(buckets)));
	libc_move(m->chain, *bucket);
	libc_keep(*bucket, made);
	m->prev = tail;
	if (tail != NULL) {
		tail->next = m;
	} else {
		head = m;
	}
	tail = m;
	nwaiting++;
	pthread_mutex_unlock(&mu);
	return -1;
}

// The request of slot is over (any request where id is 0): the slot takes
// the next request that waits, or else is free. With a limit that more
// slots run than (threads that slept woke up), it is free although a
// request waits, which a slot that runs then takes when its own is over.
static void release(int slot, int64_t id)
{
	if (slot < 0 || slot >= nslots) {
		return;
	}
	pthread_mutex_lock(&mu);
	if (!libc_mem_at(busy, slot) || (id != 0 && libc_mem_at(holder, slot) != id)) {
		pthread_mutex_unlock(&mu);
		return;   // already over, or another request's now: a slot is in the ring once at most
	}
	for (;;) {
		OWN_LIBC_ONE(waiting, m);   // freed once Go was asked: with mu let go of, but where Go had no memory
		waiting_slot *at = limit == 0 || running <= limit ? next_waiting() : NULL;
		if (at == NULL) {
			libc_mem_at(busy, slot) = false;
			libc_mem_at(holder, slot) = 0;
			libc_mem_at(ring, (first + nfree) % nslots) = slot;
			nfree++;
			running -= limit > 0;
			break;
		}
		taken_from(m, at);
		// The slot stays busy while Go is asked, so nothing else takes it,
		// and is the next request's from now on.
		int64_t next = libc_at(m).id;
		int32_t ref = libc_at(m).ref;
		libc_mem_at(holder, slot) = next;
		pthread_mutex_unlock(&mu);
		if (goIsolatedTake(slot, next, ref)) {
			return;
		}
		pthread_mutex_lock(&mu);   // no memory for its event
	}
	pthread_mutex_unlock(&mu);
}

void cairo_isolated_release(int slot)
{
	release(slot, 0);
}

void cairo_isolated_over(int tid, int64_t id)
{
	if (serving == id) {
		serving = 0;
	}
	// Only the request that holds the slot ends it here: 0 would match any.
	if (id > 0 && tid >= 0 && tid < CAIRO_MAX_THREADS && slot_of[tid] >= 0) {
		release(slot_of[tid], id);
	}
}

void cairo_isolated_ended(int slot, int64_t id)
{
	if (id != 0) {
		release(slot, id);
	}
}

void cairo_request_over(int64_t id)
{
	cairo_isolated_over(cairo_thread_id(), id);
}

void cairo_isolated_began(int64_t id)
{
	serving = id;
}

// Gives the next request that waits a free slot, when the limit has room
// for one: its slot, id and Go's number, with mu let go of. False, with mu
// held, when there is none. With mu held.
static bool admitted(int *slot, int64_t *id, int32_t *ref)
{
	OWN_LIBC_ONE(waiting, m);   // freed once mu is let go of
	waiting_slot *at = may_take() ? next_waiting() : NULL;
	if (at == NULL) {
		return false;
	}
	taken_from(m, at);
	*id = libc_at(m).id;
	*ref = libc_at(m).ref;
	*slot = take_slot(*id);
	pthread_mutex_unlock(&mu);
	return true;
}

// Gives the requests that wait to free slots while the limit has room.
// With mu held, which it lets go of while Go is asked.
static void admit(void)
{
	int s;
	int64_t id;
	int32_t ref;
	while (admitted(&s, &id, &ref)) {
		if (!goIsolatedTake(s, id, ref)) {
			release(s, id);   // no memory for its event
		}
		pthread_mutex_lock(&mu);
	}
}

void cairo_isolated_asleep(int tid)
{
	if (limit == 0 || serving == 0) {   // limit is written before the threads start
		return;
	}
	int slot = slot_of[tid];
	pthread_mutex_lock(&mu);
	if (slot >= 0 && slot < nslots && libc_mem_at(busy, slot) && libc_mem_at(holder, slot) == serving) {
		gave = true;
		running--;
		admit();
	}
	pthread_mutex_unlock(&mu);
}

void cairo_isolated_awake(void)
{
	if (!gave) {
		return;
	}
	gave = false;
	pthread_mutex_lock(&mu);
	running++;
	pthread_mutex_unlock(&mu);
}
