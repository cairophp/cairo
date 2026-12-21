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
// ever waited at once.
typedef struct waiting {
	struct waiting *prev, *next;   // the list
	struct waiting *chain;         // the next entry of its bucket
	int64_t id;
	int64_t at;                    // since when it waits
	int32_t ref;                   // Go's number for the request
} waiting;
static waiting *head, *tail;
static waiting **buckets;
static size_t nbuckets;           // a power of two, or 0
static size_t nwaiting;
static int64_t newest_after;      // cairo_isolated_policy()
static int *ring;                 // the free slots, first in, first out
static int nslots, first, nfree;
static bool *busy;
// The request each busy slot holds: only that request's end frees it, so a
// request that ends late (or twice) never frees the slot under the next one.
static int64_t *holder;
// Written before the thread runs (Go starts it after), read by the thread.
static int slot_of[CAIRO_MAX_THREADS];

static size_t bucket_of(int64_t id, size_t n)
{
	return (size_t)(((uint64_t)id * 0x9E3779B97F4A7C15ull) >> 32) & (n - 1);
}

// Makes room in the table for one more entry: twice the buckets once there
// is an entry for each. With mu held. Returns false when there is no memory.
static bool table_room(void)
{
	if (nwaiting < nbuckets) {
		return true;
	}
	size_t n = nbuckets ? nbuckets * 2 : 256;
	waiting **nb = calloc(n, sizeof(*nb));
	if (nb == NULL) {
		return nbuckets > 0;   // the chains get longer, nothing is lost
	}
	for (waiting *w = head; w != NULL; w = w->next) {
		size_t b = bucket_of(w->id, n);
		w->chain = nb[b];
		nb[b] = w;
	}
	free(buckets);
	buckets = nb;
	nbuckets = n;
	return true;
}

// With mu held.
static void list_unlink(waiting *w)
{
	if (w->prev != NULL) {
		w->prev->next = w->next;
	} else {
		head = w->next;
	}
	if (w->next != NULL) {
		w->next->prev = w->prev;
	} else {
		tail = w->prev;
	}
}

// Takes w out of the table and the list. With mu held.
static void take_out(waiting *w)
{
	waiting **p = &buckets[bucket_of(w->id, nbuckets)];
	while (*p != w) {
		p = &(*p)->chain;
	}
	*p = w->chain;
	list_unlink(w);
	nwaiting--;
}

int cairo_isolated_start(int n)
{
	pthread_mutex_lock(&mu);
	while (head != NULL) {   // of an engine before this one in the process
		waiting *w = head;
		head = w->next;
		free(w);
	}
	tail = NULL;
	free(buckets);
	buckets = NULL;
	nbuckets = 0;
	nwaiting = 0;
	free(ring);
	free(busy);
	free(holder);
	ring = n > 0 ? calloc((size_t)n, sizeof(*ring)) : NULL;
	busy = n > 0 ? calloc((size_t)n, sizeof(*busy)) : NULL;
	holder = n > 0 ? calloc((size_t)n, sizeof(*holder)) : NULL;
	int failed = n > 0 && (ring == NULL || busy == NULL || holder == NULL);
	nslots = failed ? 0 : n;
	first = 0;
	nfree = nslots;
	for (int i = 0; i < nslots; i++) {
		ring[i] = i;
	}
	pthread_mutex_unlock(&mu);
	for (int i = 0; i < CAIRO_MAX_THREADS; i++) {
		slot_of[i] = -1;
	}
	return failed ? -1 : 0;
}

void cairo_isolated_policy(int64_t newest_after_ns)
{
	pthread_mutex_lock(&mu);
	newest_after = newest_after_ns;
	pthread_mutex_unlock(&mu);
}

static int64_t now_ns(void)
{
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (int64_t)ts.tv_sec * 1000000000 + ts.tv_nsec;
}

// Takes the request that is to run next out of the queue: the oldest, or
// the newest once the oldest has waited past newest_after. With mu held.
static waiting *take_waiting(void)
{
	waiting *w = head;
	if (w == NULL) {
		return NULL;
	}
	if (newest_after > 0 && now_ns() - w->at > newest_after) {
		w = tail;
	}
	take_out(w);
	return w;
}

int cairo_isolated_remove(int64_t id)
{
	pthread_mutex_lock(&mu);
	waiting *w = nbuckets ? buckets[bucket_of(id, nbuckets)] : NULL;
	while (w != NULL && w->id != id) {
		w = w->chain;
	}
	if (w != NULL) {
		take_out(w);
	}
	pthread_mutex_unlock(&mu);
	free(w);
	return w != NULL;
}

void cairo_isolated_place(int tid, int slot)
{
	slot_of[tid] = slot;
}

// Takes the free slot that has been free the longest. With mu held.
static int take_slot(int64_t id)
{
	int s = ring[first];
	first = (first + 1) % nslots;
	nfree--;
	busy[s] = true;
	holder[s] = id;
	return s;
}

int cairo_isolated_dispatch(int64_t id, int32_t ref)
{
	pthread_mutex_lock(&mu);
	if (nfree > 0) {
		int s = take_slot(id);
		pthread_mutex_unlock(&mu);
		return s;
	}
	pthread_mutex_unlock(&mu);
	waiting *m = calloc(1, sizeof(*m));   // the id alone: Go keeps the event
	if (m == NULL) {
		return -2;
	}
	m->id = id;
	m->ref = ref;
	m->at = now_ns();
	pthread_mutex_lock(&mu);
	if (nfree > 0) {   // a slot came free meanwhile
		int s = take_slot(id);
		pthread_mutex_unlock(&mu);
		free(m);
		return s;
	}
	if (!table_room()) {
		pthread_mutex_unlock(&mu);
		free(m);
		return -2;
	}
	size_t b = bucket_of(id, nbuckets);
	m->chain = buckets[b];
	buckets[b] = m;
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
// the next request that waits, or else is free.
static void release(int slot, int64_t id)
{
	if (slot < 0 || slot >= nslots) {
		return;
	}
	pthread_mutex_lock(&mu);
	if (!busy[slot] || (id != 0 && holder[slot] != id)) {
		pthread_mutex_unlock(&mu);
		return;   // already over, or another request's now: a slot is in the ring once at most
	}
	for (;;) {
		waiting *m = take_waiting();
		if (m == NULL) {
			busy[slot] = false;
			holder[slot] = 0;
			ring[(first + nfree) % nslots] = slot;
			nfree++;
			break;
		}
		// The slot stays busy while Go is asked, so nothing else takes it,
		// and is the next request's from now on.
		holder[slot] = m->id;
		pthread_mutex_unlock(&mu);
		int64_t next = m->id;
		int32_t ref = m->ref;
		free(m);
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
