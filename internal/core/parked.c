// The fibers that wait on their PHP thread, and their timers. See parked.h.

#include <stdint.h>

#include <php.h>
#include <zend_fibers.h>

#include "deadlock.h"
#include "fiber_local.h"
#include "fibers.h"
#include "loop.h"
#include "under.h"
#include "parked.h"
#include "own.h"

// One wait. It lives on the stack of the fiber that waits, inside
// cairo_park(), and is listed in the tables below from before the fiber
// suspends until the wait is woken or, when something else resumed the
// fiber, until cairo_park() returns: nothing points to it after that.
struct parked;

// The waits of one request, for those who end them with its context
// (cairo_parked_under()). It is in the request's memory, at one address for
// as long as the thread knows the request, so a wait finds its request's
// list with no lookup, and it stays when the last wait has left: the next
// wait of the request, which most often follows, finds it there. With one
// table entry for each request that was made when its first wait began and
// removed with its last, a fiber that waits alone paid two changes of a
// hash table a wait.
typedef struct group {
	zend_long request;
	struct parked *first;
	// How the request slept when it was last looked at (cairo_parked_look()):
	// its newest wait and its number of fibers, which tell whether any of it
	// ran since; when it is to be looked at again; and the pause after that.
	zend_long newest;
	uint32_t fibers;
	int64_t due, pause;
} group;

typedef struct parked {
	zend_long id;
	zend_long request;
	group *of;                    // its request's waits, once it is listed
	zend_fiber *fiber;            // which the function that parks it holds, in an owner
	zend_object *context;         // what it waits under; the fiber's own frame holds it
	int64_t at;                   // when its time is up, on the monotonic clock; INT64_MAX: never
	const cairo_waited *waited;   // what for, where only another task can end the wait
	zend_object *task;            // the one that a fiber in await() waits for, or NULL: nothing here wakes such a wait
	bool listed;
	bool behind;                  // of a fiber that gave way: it also ends when the thread has nothing else to run
	struct parked *prev, *next;   // the other waits of its request
	struct parked *sooner, *later;  // the other waits behind, when it is one of them
} parked;

typedef struct {
	int64_t at;
	zend_long id;
} timer;

// All per thread, in the memory of its PHP request, whose end forgets them:
// timers left behind count against its memory limits.
REQUEST_FLAG(tables);                // the two below are initialized
static __thread HashTable waits;     // wait id => its parked
static __thread HashTable requests;  // request id => its group, which the table owns
REQUEST_PTR(group *, recent);        // the group of the wait that began last
REQUEST_PTR(uint32_t, vacant);       // groups that no wait is in
REQUEST_LIST(timer, timers);         // a heap, the first one due on top
REQUEST_PTR(uint32_t, timed);        // listed waits that have a timer: the other timers are of waits that ended early
REQUEST_PTR(parked *, behind);       // the waits of the fibers that gave way, the first of them first
REQUEST_PTR(parked *, last_behind);
REQUEST_FLAG(asleep);                // a fiber waits for a task, or did at the last look (cairo_parked_look())
REQUEST_PTR(int64_t, looked);        // when that was

// Waits whose time is up at the same moment wake in the order they began.
static bool sooner(timer a, timer b)
{
	return a.at < b.at || (a.at == b.at && a.id < b.id);
}

// The timer at i goes down to its place. The place it leaves is followed by
// its address, which nothing here moves: each index is then checked by the
// comparison that the heap makes anyway.
static void sift_down(uint32_t i)
{
	uint32_t n = list_count(&timers);
	timer *hole = &list_at(&timers, i);
	timer t = *hole;
	for (uint32_t left; (left = 2 * i + 1) < n;) {
		timer *child = &list_at(&timers, left);
		i = left;
		if (left + 1 < n && sooner(list_at(&timers, left + 1), *child)) {
			child = &list_at(&timers, left + 1);
			i = left + 1;
		}
		if (!sooner(*child, t)) {
			break;
		}
		*hole = *child;
		hole = child;
	}
	*hole = t;
}

// A wait that ended early leaves its timer behind until it is due: drop
// those once they outnumber the timers still awaited.
static void drop_stale_timers(void)
{
	uint32_t kept = 0;
	for (uint32_t i = 0; i < list_count(&timers); i++) {
		timer t = list_at(&timers, i);
		if (zend_hash_index_exists(&waits, (zend_ulong)t.id)) {
			list_at(&timers, kept++) = t;
		}
	}
	list_cut(&timers, kept);
	for (uint32_t i = kept / 2; i-- > 0;) {
		sift_down(i);
	}
}

// Room for one more timer, which is where a timer can fail for lack of
// memory: add_timer() then only writes.
static void room_for_timer(void)
{
	if (list_count(&timers) > 2 * (timed + 1) + 64) {
		drop_stale_timers();
	}
	size_t least = (size_t)list_count(&timers) + 1;
	list_reserve(&timers, least < 64 ? 64 : least);
}

static void add_timer(int64_t at, zend_long id)
{
	timer t = {.at = at, .id = id};
	list_push(&timers, t);
	uint32_t i = list_count(&timers) - 1;
	timer *hole = &list_at(&timers, i);
	while (i > 0) {
		i = (i - 1) / 2;
		timer *parent = &list_at(&timers, i);
		if (!sooner(t, *parent)) {
			break;
		}
		*hole = *parent;
		hole = parent;
	}
	*hole = t;
}

// The groups that no wait is in go once they are most of the groups: their
// requests are over, or wait no more.
static void drop_vacant(void)
{
	zend_ulong request;
	group *g;
	EACH_NUM_PTR(&requests, request, g) {
		if (g->first == NULL) {
			zend_hash_index_del(&requests, request);
			mem_drop(g);
		}
	}
	vacant = 0;
	recent = NULL;
}

// The group of a request, made when the thread knows none for it: the other
// thing that can fail for lack of memory, and empty until list() writes it.
static group *group_of(zend_long request)
{
	if (recent != NULL && recent->request == request) {
		return recent;
	}
	group *g = zend_hash_index_find_ptr(&requests, (zend_ulong)request);
	if (g == NULL) {
		if (vacant > 64 && vacant > zend_hash_num_elements(&requests) / 2) {
			drop_vacant();
		}
		OWN_MEM(group, made);
		mem_new_zeroed(made, 1);
		g = mem_give(made);  // the table's, from the next line on
		g->request = request;
		zend_hash_index_add_new_ptr(&requests, (zend_ulong)request, g);
		vacant++;
	}
	recent = g;
	return g;
}

// Writes p into the lists, with room made for it: nothing here can fail.
static void list(parked *p, group *g)
{
	parked *first = g->first;
	p->of = g;
	p->next = first;
	if (first != NULL) {
		first->prev = p;
	} else {
		vacant--;
	}
	g->first = p;
	p->listed = true;
	if (p->at != INT64_MAX) {
		timed++;
		add_timer(p->at, p->id);
	}
	if (p->behind) {
		p->sooner = last_behind;
		if (last_behind != NULL) {
			last_behind->later = p;
		} else {
			behind = p;
		}
		last_behind = p;
	}
	if (p->waited != NULL) {
		asleep = true;
	}
}

static void unlist(parked *p)
{
	if (p->task == NULL) {
		zend_hash_index_del(&waits, (zend_ulong)p->id);
	}
	if (p->next != NULL) {
		p->next->prev = p->prev;
	}
	if (p->prev != NULL) {
		p->prev->next = p->next;
	} else if ((p->of->first = p->next) == NULL) {
		vacant++;
	}
	if (p->at != INT64_MAX) {
		timed--;
		// Its timer goes with it where that costs nothing: the last of
		// the heap's list is a leaf. It is the last when the waits under
		// one deadline end in the order they began backwards, as those of
		// one request most often do, and such a request then leaves no
		// timer behind for drop_stale_timers().
		uint32_t n = list_count(&timers);
		if (n > 0 && list_at(&timers, n - 1).id == p->id) {
			list_cut(&timers, n - 1);
		}
	}
	if (p->behind) {
		*(p->sooner != NULL ? &p->sooner->later : &behind) = p->later;
		*(p->later != NULL ? &p->later->sooner : &last_behind) = p->sooner;
	}
	p->listed = false;
}

void cairo_parked_shutdown(void)
{
	// After a fatal error PHP drops the request's memory as it is. The
	// waits are forgotten all the same: they were on stacks that are freed.
	if (!CG(unclean_shutdown)) {
		if (tables) {
			group *g;
			EACH_PTR(&requests, g) {
				mem_drop(g);
			}
			table_end(&waits);
			table_end(&requests);
		}
		list_drop(&timers);
	}
	request_forget(tables);
	request_forget(recent);
	request_forget(vacant);
	request_forget(timers);
	request_forget(timed);
	request_forget(behind);
	request_forget(last_behind);
	request_forget(asleep);
	request_forget(looked);
}

void cairo_parked_wake(zend_long id)
{
	parked *p = tables ? zend_hash_index_find_ptr(&waits, (zend_ulong)id) : NULL;
	if (p != NULL) {
		unlist(p);
		cairo_fibers_queue(p->fiber);
	}
}

int64_t cairo_parked_tick(int64_t now)
{
	if (list_count(&timers) == 0) {
		return -1;
	}
	while (list_count(&timers) > 0 && list_at(&timers, 0).at <= now) {
		zend_long id = list_at(&timers, 0).id;
		timer last = list_pop(&timers);
		if (list_count(&timers) > 0) {
			list_at(&timers, 0) = last;
			sift_down(0);
		}
		cairo_parked_wake(id);
	}
	return list_count(&timers) == 0 ? -1 : list_at(&timers, 0).at - now;
}

// The tests' binary defines it (test/probe/park_fault.go) to raise a fatal
// error where a wait begins, as the lack of memory for the wait's place in
// the tables does, at a moment of the test's choosing; no other binary has
// it.
extern void cairo_park_test_fault(void) __attribute__((weak));

// Lists p, a wait of the running fiber, which the caller then suspends.
// False with an exception thrown: there is no fiber to park, it may not
// suspend, or the id is taken.
//
// p is on the fiber's stack, and a fatal error jumps out of the fiber, whose
// stack PHP then frees while code of the app still runs (its shutdown
// functions). So nothing may fail from the moment a table points to p until
// end() has taken it out again: what throws comes first, then what needs
// memory, and p is written last. The caller suspends at once and calls
// end() before anything else.
static bool begin(parked *p)
{
	if (UNEXPECTED(!cairo_fiber_may_suspend())) {
		return false;
	}
	p->fiber = EG(active_fiber);
	if (cairo_park_test_fault != NULL) {
		cairo_park_test_fault();
	}
	if (!tables) {
		zend_hash_init(&waits, 64, NULL, NULL, 0);
		zend_hash_init(&requests, 64, NULL, NULL, 0);
		tables = true;
	}
	if (p->at != INT64_MAX) {
		room_for_timer();
	}
	group *g = group_of(p->request);
	if (p->task == NULL && zend_hash_index_add_ptr(&waits, (zend_ulong)p->id, p) == NULL) {
		zend_throw_error(NULL, "cairo_park(): wait " ZEND_LONG_FMT " is taken", p->id);
		return false;
	}
	list(p, g);
	return true;
}

// The fiber of p runs again. Its caller lets go of the fiber as it returns.
static void end(parked *p)
{
	if (p->listed) {
		unlist(p);  // not woken: the fiber is being destroyed, or was resumed by other code
	}
}

void cairo_park_fiber(zend_long id, zend_object *context, zend_long request, int64_t at, int kind, const cairo_waited *waited)
{
	OWN_VAL(ret);
	OWN_OBJ(self);
	parked p = {.id = id, .request = request, .context = context, .at = at, .waited = waited};
	if (!begin(&p)) {
		return;
	}
	obj_share(&self, &p.fiber->std);
	int64_t began = cairo_wait_began(request);
	cairo_fiber_suspend_asked(val_out(&ret));
	end(&p);
	if (began != 0) {
		cairo_wait_ended(request, kind, began);
	}
}

// What a fiber in await() waits for (deadlock.h).
static void joined_on(cairo_look *look, void *task)
{
	cairo_deadlock_on(look, task);
}

void cairo_park_joined(zend_object *task, zend_object *context, zend_long request, zval *ret)
{
	OWN_OBJ(self);
	cairo_waited waited = {.on = joined_on, .wait = task};
	parked p = {.id = cairo_under_wait_id(), .request = request, .context = context, .at = INT64_MAX, .waited = &waited, .task = task};
	if (begin(&p)) {
		obj_share(&self, &p.fiber->std);
		cairo_fiber_suspend_asked(ret);
		end(&p);
	}
}

// How the request of g sleeps, when every wait of it on the thread is one
// that only another task can end, with no limit nearer than its request's
// own: false otherwise. In count how many waits are a task's to end, and in
// newest the latest of them.
static bool sleeps(const group *g, uint32_t *count, zend_long *newest)
{
	bool all = true;
	*count = 0;
	*newest = 0;
	for (const parked *p = g->first; p != NULL; p = p->next) {
		if (p->waited == NULL || p->at < cairo_deadlock_limit(p->context)) {
			all = false;
		}
		if (p->waited != NULL) {
			(*count)++;
			*newest = p->id > *newest ? p->id : *newest;
		}
	}
	return all;
}

// The request of g sleeps, in count waits that only a task can end: whether
// nothing can end one, and then its waits are ended with an error.
static bool deadlocked(const group *g, uint32_t count)
{
	OWN_LIBC_MEM(cairo_asleep, fibers);
	if (!libc_mem_new(fibers, count)) {
		return false;
	}
	uint32_t i = 0;
	for (const parked *p = g->first; p != NULL && i < count; p = p->next) {
		libc_mem_at(fibers, i++) = (cairo_asleep){.fiber = p->fiber, .context = p->context, .waited = p->waited, .task = p->task};
	}
	return cairo_deadlock(g->request, libc_mem_of(fibers), count);
}

#define LOOK_EVERY 1000000000LL       // nanoseconds: a request has slept for one of these when it is checked
#define LOOK_SELDOM (64 * LOOK_EVERY)  // between two checks of one that sleeps on, where something can still wake it
#define LOOK_FOR 5000000LL            // the time that the checks of one look have; the others wait for the next

// The request of g, asleep at this look too: checked when its time for that
// has come and the look has some left. When to look again for its sake, or
// INT64_MAX.
static int64_t look_into(group *g, uint32_t count, zend_long newest, int64_t now)
{
	const cairo_request_fibers fibers = cairo_local_fibers(g->request);
	if (g->newest != newest || g->fibers != fibers.bound) {
		g->newest = newest;
		g->fibers = fibers.bound;
		g->pause = LOOK_EVERY;
		g->due = now + LOOK_EVERY;
	}
	if (fibers.bound != count) {
		return INT64_MAX;  // one of its fibers waits for something else, and runs again before this can change
	}
	if (g->due <= now) {
		if (cairo_under_now() > now + LOOK_FOR) {
			return now + LOOK_EVERY;
		}
		if (deadlocked(g, count)) {
			return INT64_MAX;
		}
		g->pause = g->pause < LOOK_SELDOM ? 2 * g->pause : LOOK_SELDOM;
		g->due = now + g->pause;
	}
	return g->due;
}

// A request that slept through the last look, with none of its fibers run
// since, is checked. A check follows what the request's fibers hold, which
// takes from microseconds to some milliseconds, so one that can still be
// woken (a channel in a static, which another request sends on) is checked
// again after a pause that doubles. Only code that ran on the thread can
// have changed anything, and it comes back to the loop, which asks here: a
// thread that sleeps is woken for the checks that are due and nothing else.
int64_t cairo_parked_look(int64_t now)
{
	if (!asleep) {
		return -1;
	}
	if (now < looked + LOOK_EVERY) {
		return looked + LOOK_EVERY - now;
	}
	looked = now;
	asleep = false;
	int64_t next = INT64_MAX;
	group *g;
	EACH_PTR(&requests, g) {
		uint32_t count;
		zend_long newest;
		if (g->first == NULL) {
			continue;
		}
		if (sleeps(g, &count, &newest)) {
			int64_t again = look_into(g, count, newest, now);
			next = again < next ? again : next;
		}
		asleep = asleep || count > 0;
	}
	return next == INT64_MAX ? -1 : next - now;
}

bool cairo_parked_behind(void)
{
	return behind != NULL;
}

void cairo_parked_go_on(void)
{
	if (behind != NULL) {
		cairo_parked_wake(behind->id);
	}
}

// cairo_park(int $id, object $context, int $request, int $at, int $kind): void
// Parks the running fiber as wait $id, which no other wait of the thread
// ever had, under $context of request $request: it runs again at the
// loop's next turn after cairo_wake($id), or once the clock that hrtime()
// reads is at $at (PHP_INT_MAX: never). $kind is what it waits in, for the
// probe of its request (the constants of Waits).
PHP_FUNCTION(cairo_park)
{
	zend_long id, request, at, kind;
	zend_object *context;
	ZEND_PARSE_PARAMETERS_START(5, 5)
		Z_PARAM_LONG(id)
		Z_PARAM_OBJ(context)
		Z_PARAM_LONG(request)
		Z_PARAM_LONG(at)
		Z_PARAM_LONG(kind)
	ZEND_PARSE_PARAMETERS_END();
	cairo_park_fiber(id, context, request, at, (int)kind, NULL);
}

// cairo_give_way(int $id, object $context, int $request, int $at): void
// Parks the running fiber as cairo_park() does, for a fiber that has more to
// run and lets the others of its thread go first: it runs again once the
// thread has nothing else to run, and at $at at the latest. The probe of
// its request is told of no wait: its code is queued behind other fibers,
// which is PHP's time, and the stretch it was in goes on (loop.h).
PHP_FUNCTION(cairo_give_way)
{
	zend_long id, request, at;
	zend_object *context;
	ZEND_PARSE_PARAMETERS_START(4, 4)
		Z_PARAM_LONG(id)
		Z_PARAM_OBJ(context)
		Z_PARAM_LONG(request)
		Z_PARAM_LONG(at)
	ZEND_PARSE_PARAMETERS_END();
	OWN_VAL(ret);
	OWN_OBJ(self);
	parked p = {.id = id, .request = request, .context = context, .at = at, .behind = true};
	if (begin(&p)) {
		obj_share(&self, &p.fiber->std);
		cairo_stretch stretch = cairo_loop_gave_way();
		cairo_fiber_suspend_asked(val_out(&ret));
		end(&p);
		cairo_loop_went_on(request, stretch);
	}
}

// cairo_wake(int $id): void
// Ends wait $id if it still goes on: its fiber runs at the loop's next turn.
PHP_FUNCTION(cairo_wake)
{
	zend_long id;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(id)
	ZEND_PARSE_PARAMETERS_END();
	cairo_parked_wake(id);
}

// cairo_parked_by(Fiber $fiber, int $request): int
// The id of the wait that $fiber of $request is parked in; below 0 when it
// only gave way, and 0 when it is not parked: it runs, or Go works for it.
PHP_FUNCTION(cairo_parked_by)
{
	zend_object *fiber;
	zend_long request;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_OBJ(fiber)
		Z_PARAM_LONG(request)
	ZEND_PARSE_PARAMETERS_END();
	const group *g = tables ? zend_hash_index_find_ptr(&requests, (zend_ulong)request) : NULL;
	for (const parked *p = g != NULL ? g->first : NULL; p != NULL; p = p->next) {
		if (&p->fiber->std == fiber) {
			RETURN_LONG(p->behind ? -p->id : p->id);
		}
	}
	RETURN_LONG(0);
}

// cairo_parked(): int
// How many fibers are parked on this thread and not woken yet.
PHP_FUNCTION(cairo_parked)
{
	ZEND_PARSE_PARAMETERS_NONE();
	RETURN_LONG(tables ? zend_hash_num_elements(&waits) : 0);
}

// cairo_parked_beside(int $request): bool
// Whether a fiber of a request other than $request is parked and will run
// again by itself. Under request 0 is what belongs to none and may wait for
// ever (Context::background()), and a fiber in await() is its task's to
// wake: neither is asked for.
PHP_FUNCTION(cairo_parked_beside)
{
	zend_long request;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(request)
	ZEND_PARSE_PARAMETERS_END();
	if (!tables || zend_hash_num_elements(&waits) == 0) {
		RETURN_FALSE;
	}
	group *g;
	EACH_PTR(&requests, g) {
		if (g->request == 0 || g->request == request) {
			continue;
		}
		for (const parked *p = g->first; p != NULL; p = p->next) {
			if (p->task == NULL) {
				RETURN_TRUE;
			}
		}
	}
	RETURN_FALSE;
}

// cairo_parked_under(int $request): array
// The waits of request $request that go on and that the end of a context
// ends: wait id => the context it is under.
PHP_FUNCTION(cairo_parked_under)
{
	zend_long request;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(request)
	ZEND_PARSE_PARAMETERS_END();
	const group *g = tables ? zend_hash_index_find_ptr(&requests, (zend_ulong)request) : NULL;
	if (g == NULL || g->first == NULL) {
		RETURN_EMPTY_ARRAY();
	}
	array_init(return_value);
	for (const parked *p = g->first; p != NULL; p = p->next) {
		if (p->task == NULL) {
			zval context;
			ZVAL_OBJ_COPY(&context, p->context);
			zend_hash_index_add_new(Z_ARRVAL_P(return_value), (zend_ulong)p->id, &context);
		}
	}
}
