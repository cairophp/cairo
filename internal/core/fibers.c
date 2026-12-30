// The fibers of a PHP thread, as its scheduler keeps them. See fibers.h.

#include <php.h>
#include <zend_exceptions.h>
#include <zend_extensions.h>
#include <zend_fibers.h>
#include <zend_interfaces.h>
#include <zend_observer.h>

#include "extension.h"
#include "fiber_data.h"
#include "fiber_local.h"
#include "fiber_output.h"
#include "fibers.h"
#include "giveway.h"
#include "loop.h"
#include "parked.h"
#include "sync_semaphore.h"
#include "worlds.h"
#include "own.h"

// The fibers that wait for their next job. A new one costs a stack mmap
// and, when it is freed, a TLB shootdown on every CPU that runs a thread of
// the process: with a fixed 64, a thread that had more requests waiting
// than that mapped and unmapped a stack for each of the others, and served
// a quarter fewer on two CPUs. So a thread keeps as many as its load used,
// CAIRO_IDLE_MAX at most, and gives back those it did not need: every
// CAIRO_IDLE_PERIOD, half of the ones above CAIRO_IDLE_FLOOR that nothing
// took since the last time, the oldest first. A burst's fibers are gone
// some ten seconds after it, and never more are kept than the burst itself
// had (cairophp/benchmarks, IMPROVEMENTS.md, step 46).
#define CAIRO_IDLE_MAX 1024
#define CAIRO_IDLE_FLOOR 8
#define CAIRO_IDLE_PERIOD 1000000000  // ns

// The Cairo\Context that a fiber is bound to, or NULL: a reference, in what
// Cairo keeps for the fiber (fiber_data.h).
static zend_always_inline zend_object *bound_to(const zend_fiber_context *ctx)
{
	const cairo_fiber_data *d = cairo_fiber_data_of(ctx);
	return d != NULL ? d->context : NULL;
}

// All per thread, in the memory of its PHP request, whose end forgets them.
// Each list holds a reference to its fibers: a place of one is a fiber's
// object, or empty.
REQUEST_LIST(zend_object *, idle);    // the last to idle is the first taken
REQUEST_PTR(uint32_t, idle_low);      // the fewest that were idle since trim_at was set
REQUEST_PTR(int64_t, trim_at);        // when cairo_fibers_trim() frees next; 0: nothing to free
REQUEST_LIST(zend_object *, ready);   // a ring as large as the list's count, a power of two: the next to resume is at head
REQUEST_PTR(uint32_t, ready_head);
REQUEST_PTR(uint32_t, ready_len);
REQUEST_PTR(int64_t, stack_deadline);  // cairo_stack_deadline()
// In libc's memory: what was kept for each fiber that was destroyed while
// bound, with its context, until release_orphans().
static __thread cairo_fiber_data *orphans;

// A fiber that begins to wait hands the thread to the next ready fiber
// itself (handoff()), while the loop that resumed it would have gone on to
// that one: cairo_run_ready() says how many more fibers its call may
// resume, and takes those that were handed to for its own. Each is held
// here, with the ring's reference, until the loop is back in PHP's main
// context: a fiber that runs is held by whoever resumed it, and the one
// that handed on waits itself.
#define CAIRO_HANDED_MAX 64
REQUEST_PTR(uint32_t, handoffs_left);
REQUEST_STRUCTS(zend_object *, handed, CAIRO_HANDED_MAX);
REQUEST_PTR(uint32_t, handed_count);

// The steps of a hand-off are PHP's own for a suspend and a resume, which
// are the same from PHP 8.1 to 8.6 (Zend/zend_fibers.c). A newer PHP gets
// the two switches until its steps were read.
#define CAIRO_HANDOFF_READ_UNTIL 80700

// The tests' binary defines it (test/probe/handoff.go) to count the
// hand-offs; no other binary has it.
extern void cairo_handoff_test_seen(void) __attribute__((weak));

static void fiber_error(const char *message)
{
	OWN_STR(name);
	str_set_lit(&name, "FiberError");
	zend_throw_error(zend_lookup_class(str_of(&name)), "%s", message);
}

bool cairo_fiber_may_switch(void)
{
	if (UNEXPECTED(zend_fiber_switch_blocked())) {
		fiber_error("Cannot switch fibers in current execution context");
		return false;
	}
	return true;
}

static bool suspended(const zend_fiber *fiber)
{
	return fiber->context.status == ZEND_FIBER_STATUS_SUSPENDED && fiber->caller == NULL;
}

#if PHP_VERSION_ID < 80400
// PHP below 8.4 has no zend_fiber_resume() and zend_fiber_suspend() to
// call. The three functions below are theirs, adapted from
// Zend/zend_fibers.c of PHP 8.3 (third_party/NOTICES).
static zend_fiber_transfer transfer_to(zend_fiber_context *to, zval *value)
{
	zend_fiber_transfer transfer = {.context = to, .flags = 0};
	ZVAL_NULL(&transfer.value);
	if (value != NULL) {
		val_share(&transfer.value, value);
	}
	zend_fiber_switch_context(&transfer);
	if (UNEXPECTED(transfer.flags & ZEND_FIBER_TRANSFER_FLAG_BAILOUT)) {
		EG(active_fiber) = NULL;
		zend_bailout();  // a fatal error over there is one here
	}
	return transfer;
}

static void transferred(zend_fiber_transfer *transfer, zval *ret)
{
	if (transfer->flags & ZEND_FIBER_TRANSFER_FLAG_ERROR) {
		// Not zend_throw_exception_object(): an unwind (exit) is no Throwable.
		zend_throw_exception_internal(Z_OBJ(transfer->value));
		return;
	}
	val_move(ret, &transfer->value);
}
#endif

void cairo_fiber_resume(zend_fiber *fiber, zval *value, zval *ret)
{
	ZVAL_NULL(ret);
#if PHP_VERSION_ID >= 80400
	zend_fiber_resume(fiber, value, ret);
#else
	zend_fiber *previous = EG(active_fiber);
	fiber->stack_bottom->prev_execute_data = EG(current_execute_data);
	if (previous != NULL) {
		previous->execute_data = EG(current_execute_data);
	}
	fiber->caller = EG(current_fiber_context);
	EG(active_fiber) = fiber;
	zend_fiber_transfer transfer = transfer_to(fiber->previous, value);
	EG(active_fiber) = previous;
	transferred(&transfer, ret);
#endif
}

bool cairo_fiber_may_suspend(void)
{
	const zend_fiber *fiber = EG(active_fiber);
	if (UNEXPECTED(fiber == NULL)) {
		fiber_error("Cannot suspend outside of a fiber");
		return false;
	}
	if (UNEXPECTED(fiber->flags & ZEND_FIBER_FLAG_DESTROYED)) {
		fiber_error("Cannot suspend in a force-closed fiber");
		return false;
	}
	return cairo_fiber_may_switch();
}

void cairo_fiber_turn(zend_fiber_context *to)
{
	cairo_giveway_turn();
	cairo_extensions_turn(to);
}

// The ready fiber that the running one, which begins to wait, can hand the
// thread to: the loop resumed the running one and may resume more, and the
// next in the ring still waits to be resumed. Only a fiber of a request: one
// that the app made itself (new Fiber, which await() queues as any other)
// runs with the values of the code that resumed it, which is the loop's,
// and a switch from here would give it this fiber's.
static zend_always_inline zend_fiber *next_to_hand_to(const zend_fiber *fiber)
{
#if PHP_VERSION_ID < CAIRO_HANDOFF_READ_UNTIL
	if (handoffs_left == 0 || ready_len == 0 || fiber->caller != EG(main_fiber_context)) {
		return NULL;
	}
	zend_fiber *next = (zend_fiber *)list_at(&ready, ready_head);
	if (next != fiber && suspended(next) && cairo_fiber_bound(&next->context) && handed_count < CAIRO_HANDED_MAX) {
		return next;
	}
#else
	(void)fiber;
#endif
	return NULL;
}

// from, which the loop resumed from PHP's main context, suspends, and to,
// the ring's first, goes on in its place as if the loop had resumed it:
// PHP's steps for a suspend and for a resume (zend_fiber_suspend(),
// zend_fiber_resume(); third_party/NOTICES) with the one switch between
// them. Nothing here can fail before the switch: the wait that from begins
// is listed already (parked.c).
static void handoff(zend_fiber *from, zend_fiber *to, zval *ret)
{
	obj_move(&handed[handed_count], &list_at(&ready, ready_head));
	handed_count++;
	ready_head = (ready_head + 1) & (list_count(&ready) - 1);
	ready_len--;
	handoffs_left--;
	if (UNEXPECTED(cairo_handoff_test_seen != NULL)) {
		cairo_handoff_test_seen();
	}
	zend_fiber_context *loop = from->caller;
	zend_execute_data *resumer = from->stack_bottom->prev_execute_data;
	from->execute_data = EG(current_execute_data);
	from->stack_bottom->prev_execute_data = NULL;
	from->previous = EG(current_fiber_context);
	from->caller = NULL;
	to->stack_bottom->prev_execute_data = resumer;
	to->caller = loop;
	EG(active_fiber) = to;
	cairo_loop_resumes();
	cairo_fiber_turn(&to->context);  // no switch from the main context tells of this turn
	zend_fiber_transfer transfer = {.context = to->previous, .flags = 0};
	ZVAL_NULL(&transfer.value);
	zend_fiber_switch_context(&transfer);
	if (UNEXPECTED(transfer.flags & ZEND_FIBER_TRANSFER_FLAG_BAILOUT)) {
		EG(active_fiber) = NULL;
		zend_bailout();  // a fatal error over there is one here
	}
	// PHP keeps the active fiber with what a context saves as it switches
	// away, which was `to` here: whoever resumes from makes it the active
	// one, and this is where it would have been set back.
	EG(active_fiber) = from;
	if (transfer.flags & ZEND_FIBER_TRANSFER_FLAG_ERROR) {
		// Not zend_throw_exception_object(): an unwind (exit) is no Throwable.
		zend_throw_exception_internal(Z_OBJ(transfer.value));
		return;
	}
	val_move(ret, &transfer.value);
}

void cairo_fiber_suspend_asked(zval *ret)
{
	ZVAL_NULL(ret);
	zend_fiber *fiber = EG(active_fiber);
	zend_fiber *next = next_to_hand_to(fiber);
	if (next != NULL) {
		handoff(fiber, next, ret);
		return;
	}
#if PHP_VERSION_ID >= 80400
	zend_fiber_suspend(fiber, NULL, ret);
#else
	zend_fiber_context *caller = fiber->caller;
	fiber->execute_data = EG(current_execute_data);
	fiber->stack_bottom->prev_execute_data = NULL;
	fiber->previous = EG(current_fiber_context);
	fiber->caller = NULL;
	zend_fiber_transfer transfer = transfer_to(caller, NULL);
	transferred(&transfer, ret);
#endif
}

zend_result cairo_fiber_suspend(zval *ret)
{
	if (!cairo_fiber_may_suspend()) {
		ZVAL_NULL(ret);
		return FAILURE;
	}
	cairo_fiber_suspend_asked(ret);
	return EG(exception) == NULL ? SUCCESS : FAILURE;
}

// A fiber's context is released only from PHP functions, never while a
// fiber is destroyed: what the context holds may have destructors, and PHP
// code must not run inside a fiber switch. PHP destroys a fiber that has
// ended inside the switch back from it, where nothing may fail, so the list
// takes no memory: the context waits in what was kept for its fiber (d),
// which is listed as it is and freed once the context is released.
bool cairo_fiber_context_destroyed(cairo_fiber_data *d)
{
	if (d->context == NULL) {
		return false;
	}
	d->orphan = orphans;
	orphans = d;
	return true;
}

static void release_orphans(void)
{
	cairo_fiber_output_release();
	while (orphans != NULL) {
		cairo_fiber_data *d = orphans;
		orphans = d->orphan;
		cairo_semaphore_task_ended(d->context);
		OWN_OBJ(context);  // let go of at the end of the turn: that can run PHP code, which finds the list in order
		obj_move(&context, &d->context);
		cairo_fiber_data_free(d);
	}
}

// Frees the list and leaves the contexts, which PHP frees with the request's
// other objects.
static void drop_orphans(void)
{
	while (orphans != NULL) {
		cairo_fiber_data *d = orphans;
		orphans = d->orphan;
		cairo_fiber_data_free(d);
	}
}

static void set_context(zend_fiber_context *ctx, zend_object *context)
{
	cairo_fiber_data *d = context != NULL ? cairo_fiber_data_for(ctx) : cairo_fiber_data_of(ctx);
	if (d == NULL) {
		return;  // nothing to take off, or no memory: the fiber stays bound to none
	}
	if (d->context != NULL && d->context != context) {
		cairo_semaphore_task_ended(d->context);  // before the fiber lets go of it
	}
	if (context != NULL) {
		static __thread uint64_t tasks;  // never counted back: a number names one task for the thread's life
		d->task = ++tasks;
		obj_share(&d->context, context);
	} else {
		obj_drop(&d->context);
	}
}

uint64_t cairo_running_task(int64_t *request)
{
	zend_fiber_context *owner = cairo_fiber_owner();
	const cairo_fiber_data *d = owner != NULL ? cairo_fiber_data_of(owner) : NULL;
	if (d == NULL || d->context == NULL) {
		*request = 0;
		return 0;
	}
	*request = d->request;
	return d->task;
}

bool cairo_fiber_bound(const zend_fiber_context *ctx)
{
	return bound_to(ctx) != NULL;
}

zend_fiber_context *cairo_fiber_owner_of(zend_fiber_context *ctx)
{
	while (ctx != NULL && bound_to(ctx) == NULL && ctx != EG(main_fiber_context) && ctx->kind == zend_ce_fiber) {
		ctx = zend_fiber_from_context(ctx)->caller;
	}
	return ctx;
}

zend_fiber_context *cairo_fiber_owner(void)
{
	return cairo_fiber_owner_of(EG(current_fiber_context));
}

zend_object *cairo_fiber_own(void)
{
	zend_fiber_context *owner = cairo_fiber_owner();
	return owner != NULL ? bound_to(owner) : NULL;
}

bool cairo_fiber_parks(void)
{
	return EG(active_fiber) != NULL && bound_to(EG(current_fiber_context)) != NULL;
}

// cairo_fiber_context(bool $owner = false): ?object
// The context that the running fiber is bound to, or the thread's own code
// when no fiber runs (a classic request); null when it has none. With
// $owner, the context of the fiber whose request the code belongs to
// (cairo_fiber_owner()).
PHP_FUNCTION(cairo_fiber_context)
{
	bool owner = false;
	ZEND_PARSE_PARAMETERS_START(0, 1)
		Z_PARAM_OPTIONAL
		Z_PARAM_BOOL(owner)
	ZEND_PARSE_PARAMETERS_END();
	zend_fiber_context *ctx = owner ? cairo_fiber_owner() : EG(current_fiber_context);
	zend_object *context = ctx != NULL ? bound_to(ctx) : NULL;
	if (context == NULL) {
		RETURN_NULL();
	}
	RETURN_OBJ_COPY(context);
}

// Where a context keeps the one that Context::run() has made current in its
// fiber for a while: its property `running` (context.php). Every bound
// context is a Cairo\Context, a final class, so the place of the property
// in the object is looked up once for the thread.
static zval *running_of(zend_object *context)
{
	static __thread uint32_t offset;
	if (offset == 0) {
		zend_property_info *info = zend_hash_str_find_ptr(&context->ce->properties_info, ZEND_STRL("running"));
		if (info == NULL || (info->flags & ZEND_ACC_STATIC)) {
			return NULL;
		}
		offset = info->offset;
	}
	return OBJ_PROP(context, offset);
}

zend_object *cairo_fiber_current(void)
{
	zend_fiber_context *ctx = EG(current_fiber_context);
	zend_object *context = ctx != NULL ? bound_to(ctx) : NULL;
	if (context != NULL) {
		zval *running = running_of(context);
		if (running != NULL && Z_TYPE_P(running) == IS_OBJECT) {
			context = Z_OBJ_P(running);
		}
	}
	return context;
}

// Cairo\Internal\CurrentContext::current(): Cairo\Context
// Context::current(), which Cairo\Context inherits: the context that the
// running fiber is bound to, or the one that Context::run() has named
// there for as long as its function runs. Code that is bound to none gets
// the context of what runs outside every request, which PHP keeps
// (Context::background()).
static ZEND_METHOD(Cairo_Internal_CurrentContext, current)
{
	ZEND_PARSE_PARAMETERS_NONE();
	zend_object *context = cairo_fiber_current();
	if (context == NULL) {
		OWN_STR(name);
		str_set_lit(&name, "Cairo\\Context");
		zend_class_entry *ce = zend_lookup_class(str_of(&name));
		if (ce != NULL) {
			zend_call_method_with_0_params(NULL, ce, NULL, "background", return_value);
		}
		return;
	}
	RETURN_OBJ_COPY(context);
}

ZEND_BEGIN_ARG_WITH_RETURN_OBJ_INFO_EX(arginfo_current_context, 0, 0, Cairo\\Context, 0)
ZEND_END_ARG_INFO()

static const zend_function_entry current_context_methods[] = {
	ZEND_ME(Cairo_Internal_CurrentContext, current, arginfo_current_context, ZEND_ACC_PUBLIC | ZEND_ACC_STATIC)
	ZEND_FE_END
};

// cairo_fiber_bind(?Fiber $fiber, ?object $context, int $request, int $deadline = 0): void
// $fiber runs under $context from now on, for request $request (0: none),
// whose request-local statics it sees (fiber_local.h), in the world of the
// code that binds it (worlds.h). A null $fiber is the
// thread's own code, outside any fiber (a classic request), whose deadline
// is the hrtime() tick $deadline (0: none; cairo_stack_deadline()); its
// binding must be undone before the PHP request ends.
PHP_FUNCTION(cairo_fiber_bind)
{
	zval *fiber;
	zend_object *context;
	zend_long request, deadline = 0;
	ZEND_PARSE_PARAMETERS_START(3, 4)
		Z_PARAM_OBJECT_OR_NULL(fiber)
		Z_PARAM_OBJ_OR_NULL(context)
		Z_PARAM_LONG(request)
		Z_PARAM_OPTIONAL
		Z_PARAM_LONG(deadline)
	ZEND_PARSE_PARAMETERS_END();
	// Not Z_PARAM_OBJECT_OF_CLASS_OR_NULL(), which takes a class's name to
	// write: Fiber is final, so its objects are told by their class.
	if (fiber != NULL && Z_OBJCE_P(fiber) != zend_ce_fiber) {
		zend_wrong_parameter_class_or_null_error(1, "Fiber", fiber);
		RETURN_THROWS();
	}
	release_orphans();
	zend_fiber_context *ctx = fiber != NULL ? &((zend_fiber *)Z_OBJ_P(fiber))->context : EG(main_fiber_context);
	if (fiber == NULL) {
		stack_deadline = deadline;
	}
	set_context(ctx, context);
	cairo_local_bind_fiber(ctx, request);
	if (fiber != NULL) {
		cairo_world_bind_fiber(ctx, context != NULL);
	}
}

int64_t cairo_stack_deadline(void)
{
	zend_fiber_context *owner = cairo_fiber_owner();
	if (owner == NULL || owner == EG(main_fiber_context)) {
		return stack_deadline;
	}
	zend_object *context = bound_to(owner);
	// A fiber of the scheduler's parks, and its wait ends with its context:
	// but not where PHP lets it switch to no other (its collector runs a
	// destructor, before PHP 8.4), where its waits are the thread's.
	if (context == NULL || (owner == EG(current_fiber_context) && !zend_fiber_switch_blocked())) {
		return 0;
	}
	// A fiber that the app made, under a request's fiber, or that one
	// itself: the deadline is in its Cairo\Context.
	OWN_VAL(tick);
	zend_call_method_with_0_params(context, context->ce, NULL, "waittick", val_of(&tick));
	const zval *got = val_of(&tick);
	return Z_TYPE_P(got) == IS_LONG && Z_LVAL_P(got) != ZEND_LONG_MAX ? (int64_t)Z_LVAL_P(got) : 0;
}

void cairo_stack_set_deadline(int64_t tick)
{
	stack_deadline = tick;
}

int64_t cairo_fibers_trim(int64_t now)
{
	if (list_count(&idle) <= CAIRO_IDLE_FLOOR || zend_fiber_switch_blocked()) {
		trim_at = 0;
		return -1;
	}
	if (trim_at == 0) {
		idle_low = list_count(&idle);
		trim_at = now + CAIRO_IDLE_PERIOD;
	}
	if (now < trim_at) {
		return trim_at - now;
	}
	// Those below idle_low sat here for the whole period. Ending a fiber
	// switches to it, so that its stack unwinds.
	uint32_t n = idle_low > CAIRO_IDLE_FLOOR ? (idle_low - CAIRO_IDLE_FLOOR + 1) / 2 : 0;
	if (n > 0) {
		// They leave the list before the first of them ends: its code can
		// start a task, which takes a fiber from the list.
		OWN_MEM(zend_object *, gone);
		mem_new_zeroed(gone, n);
		uint32_t left = list_count(&idle) - n;
		for (uint32_t i = 0; i < n; i++) {
			obj_move(&mem_at(gone, i), &list_at(&idle, i));
		}
		for (uint32_t i = 0; i < left; i++) {
			obj_move(&list_at(&idle, i), &list_at(&idle, i + n));
		}
		list_cut(&idle, left);
		for (uint32_t i = 0; i < n; i++) {
			obj_drop(&mem_at(gone, i));
		}
	}
	if (list_count(&idle) <= CAIRO_IDLE_FLOOR) {
		trim_at = 0;
		return -1;
	}
	idle_low = list_count(&idle);
	trim_at = now + CAIRO_IDLE_PERIOD;
	return CAIRO_IDLE_PERIOD;
}

// cairo_fiber_reuse(object $context, int $request, mixed $job): bool
// Hands $job to an idle fiber, bound to $context and request $request as
// by cairo_fiber_bind(), and returns once that fiber suspends or is idle
// again. False when no fiber is idle: the caller starts a new one.
PHP_FUNCTION(cairo_fiber_reuse)
{
	zend_object *context;
	zend_long request;
	zval *job;
	ZEND_PARSE_PARAMETERS_START(3, 3)
		Z_PARAM_OBJ(context)
		Z_PARAM_LONG(request)
		Z_PARAM_ZVAL(job)
	ZEND_PARSE_PARAMETERS_END();
	release_orphans();
	if (!cairo_fiber_may_switch()) {
		RETURN_THROWS();
	}
	while (list_count(&idle) > 0) {
		OWN_OBJ(taken);
		obj_move(&taken, &list_pop(&idle));  // the last leaves the list, with the list's reference
		zend_fiber *fiber = (zend_fiber *)obj_of(&taken);
		if (list_count(&idle) < idle_low) {
			idle_low = list_count(&idle);
		}
		if (EXPECTED(suspended(fiber))) {
			OWN_VAL(ret);
			set_context(&fiber->context, context);
			cairo_local_bind_fiber(&fiber->context, request);
			cairo_world_bind_fiber(&fiber->context, true);
			cairo_fiber_resume(fiber, job, val_of(&ret));
			RETURN_TRUE;
		}
	}
	RETURN_FALSE;
}

static __thread int reporting = -1;   // error_reporting, as a fiber had it that took a job last

// PHP keeps what error_reporting() set for each fiber, and a new one has the
// setting's. A fiber that takes its next job has it too, whatever the job
// before left (a script's error_reporting(), an @ that was unwound).
static void reports_as_new(void)
{
	if (EXPECTED(EG(error_reporting) == reporting)) {
		return;
	}
	bool there = false;
	const char *set = zend_ini_string_ex(ZEND_STRL("error_reporting"), 0, &there);   // NULL: nobody set it
	reporting = set == NULL ? E_ALL : (int)ZEND_STRTOL(set, NULL, 0);
	EG(error_reporting) = reporting;
}

// cairo_fiber_idle(): mixed
// The running fiber has done its job: it lets go of its context and its
// request, and waits for the next job, which cairo_fiber_reuse() returns
// here. Null when enough fibers are idle already, or when PHP is destroying
// this one (its thread ends, and what it ran caught the exit): it ends.
PHP_FUNCTION(cairo_fiber_idle)
{
	ZEND_PARSE_PARAMETERS_NONE();
	zend_fiber *fiber = EG(active_fiber);
	if (fiber == NULL) {
		fiber_error("Cannot suspend outside of a fiber");
		RETURN_THROWS();
	}
	release_orphans();
	cairo_fiber_output_idle();
	set_context(&fiber->context, NULL);
	cairo_local_bind_fiber(&fiber->context, 0);
	cairo_world_bind_fiber(&fiber->context, false);
	if (EG(exception) != NULL || (fiber->flags & ZEND_FIBER_FLAG_DESTROYED) || list_count(&idle) >= CAIRO_IDLE_MAX) {
		return;
	}
	list_push(&idle, (zend_object *)NULL);
	obj_share(&list_at(&idle, list_count(&idle) - 1), &fiber->std);
	if (cairo_fiber_suspend(return_value) == FAILURE) {
		RETURN_THROWS();
	}
	reports_as_new();
}

// cairo_suspend(?object $task = null): mixed
// Fiber::suspend() for Cairo's own PHP: the running fiber waits until
// something resumes it (cairo_ready(), Fiber::resume() with a value,
// Fiber::throw()) and returns what it is resumed with. Unlike PHP's, it can
// hand the thread straight to the next ready fiber, as a wait that begins
// in C does. $task: the one whose end alone wakes the fiber (await()), for
// the look for deadlocks (deadlock.c).
PHP_FUNCTION(cairo_suspend)
{
	zend_object *task = NULL;
	ZEND_PARSE_PARAMETERS_START(0, 1)
		Z_PARAM_OPTIONAL
		Z_PARAM_OBJ(task)
	ZEND_PARSE_PARAMETERS_END();
	const cairo_fiber_data *d = task != NULL && EG(active_fiber) != NULL ? cairo_fiber_data_of(EG(current_fiber_context)) : NULL;
	if (d != NULL && d->request != 0 && d->context != NULL) {
		cairo_park_joined(task, d->context, d->request, return_value);
	} else {
		cairo_fiber_suspend(return_value);
	}
}

// cairo_fiber_alone(): bool
// Whether the thread has no other fiber to go on with while the running one
// waits, as far as this file knows them: none is ready, and none waits for
// this one to suspend, having started it (async()) or resumed it. Whether
// one is parked or waits for Go, the scheduler knows.
PHP_FUNCTION(cairo_fiber_alone)
{
	ZEND_PARSE_PARAMETERS_NONE();
	zend_fiber *fiber = EG(active_fiber);
	RETURN_BOOL(fiber != NULL && fiber->caller == EG(main_fiber_context) && ready_len == 0);
}

uint32_t cairo_fibers_queued(void)
{
	return ready_len;
}

// The fiber takes the ring's next place, which is there and empty.
static zend_always_inline void put_ready(zend_fiber *fiber)
{
	obj_share(&list_at(&ready, (ready_head + ready_len++) & (list_count(&ready) - 1)), &fiber->std);
}

// The ring is full: twice its places, where it is, and then the fiber's.
// Those from the head to the old end move to the new end, the last first,
// each into an empty place. A function of its own that cairo_fibers_queue()
// ends in: with this inside it, every call there saved six registers.
static zend_never_inline void queue_grown(zend_fiber *fiber)
{
	uint32_t old = list_count(&ready), size = old == 0 ? 64 : old * 2;
	list_reserve(&ready, size);
	while (list_count(&ready) < size) {
		list_push(&ready, (zend_object *)NULL);
	}
	if (ready_head > 0) {
		uint32_t more = size - old;
		for (uint32_t i = old; i-- > ready_head;) {
			obj_move(&list_at(&ready, i + more), &list_at(&ready, i));
		}
		ready_head += more;
	}
	put_ready(fiber);
}

void cairo_fibers_queue(zend_fiber *fiber)
{
	if (UNEXPECTED(ready_len == list_count(&ready))) {
		queue_grown(fiber);
		return;
	}
	put_ready(fiber);
}

// cairo_ready(Fiber $fiber): void
// $fiber, which is suspended, runs again at the loop's next turn.
PHP_FUNCTION(cairo_ready)
{
	zval *fiber;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_OBJECT(fiber)
	ZEND_PARSE_PARAMETERS_END();
	if (Z_OBJCE_P(fiber) != zend_ce_fiber) {
		zend_wrong_parameter_class_error(1, "Fiber", fiber);
		RETURN_THROWS();
	}
	cairo_fibers_queue((zend_fiber *)Z_OBJ_P(fiber));
}

// Lets go of the fibers that hand-offs resumed since mark, the last first.
// In PHP's main context, where the loop let go of each fiber it resumed: a
// fiber's end can run PHP code.
static zend_always_inline void handed_drop(uint32_t mark)
{
	while (handed_count > mark) {
		handed_count--;
		obj_drop(&handed[handed_count]);
	}
}

// The loop of cairo_run_ready(): until max fibers were resumed, by it or by
// a fiber that handed on, the ring is empty or an exception is on its way.
static zend_never_inline void run_ready(zend_long max, uint32_t mark)
{
	while (max > 0 && ready_len > 0) {
		OWN_OBJ(next);  // with the ring's reference
		obj_move(&next, &list_at(&ready, ready_head));
		ready_head = (ready_head + 1) & (list_count(&ready) - 1);
		ready_len--;
		max--;
		zend_fiber *fiber = (zend_fiber *)obj_of(&next);
		if (EXPECTED(suspended(fiber))) {
			OWN_VAL(ret);
			uint32_t may = max > CAIRO_HANDED_MAX ? CAIRO_HANDED_MAX : (uint32_t)max;
			handoffs_left = may;
			cairo_loop_resumes();
			cairo_fiber_resume(fiber, NULL, val_of(&ret));
			max -= may - handoffs_left;  // those that were handed to count as this call's
			handoffs_left = 0;
		}
		obj_drop(&next);  // before the look below: a fiber's end can throw
		handed_drop(mark);
		if (UNEXPECTED(EG(exception) != NULL)) {
			return;
		}
	}
}

// cairo_run_ready(int $max): bool
// Resumes the fibers that are ready, in the order they became so, $max of
// them at most, and says whether none is left. A fiber that is not
// suspended any more (it ended, or something else resumed it) is skipped.
PHP_FUNCTION(cairo_run_ready)
{
	zend_long max;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(max)
	ZEND_PARSE_PARAMETERS_END();
	if (max > 0 && ready_len > 0 && !cairo_fiber_may_switch()) {
		RETURN_THROWS();
	}
	// What a call inside this one left (the loop run from a fiber's own
	// stack, Scheduler::drive()) is that call's again when this one is over.
	uint32_t outer = handoffs_left, mark = handed_count;
	zend_try {
		run_ready(max, mark);
	} zend_catch {
		// A fatal error in one of the fibers. PHP code still runs on the
		// thread (shutdown functions), and no fiber hands on for a loop
		// that is gone. Nothing is let go of: the memory goes as it is.
		request_forget(handoffs_left);
		request_forget(handed);
		request_forget(handed_count);
		zend_bailout();
	} zend_end_try();
	handoffs_left = outer;
	if (UNEXPECTED(EG(exception) != NULL)) {
		RETURN_THROWS();
	}
	RETURN_BOOL(ready_len == 0);
}

// PHP frees a fiber's C stack when the fiber ends, and ends the fibers that
// are still suspended at shutdown from their destructors. After a fatal
// error no destructor runs: PHP counts on its process ending. Here only the
// thread ends and another takes its place, so the stacks of its suspended
// fibers (a mapping each, and one for the guard page) are given back by
// hand. By now the destructors are over, and what is suspended stays so.
void cairo_fibers_shutdown(void)
{
	zend_objects_store *store = &EG(objects_store);
	for (uint32_t i = 1; i < store->top; i++) {
		zend_object *obj = store->object_buckets[i];
		if (!IS_OBJ_VALID(obj) || obj->ce != zend_ce_fiber) {
			continue;
		}
		zend_fiber *fiber = (zend_fiber *)obj;
		if (suspended(fiber)) {
			zend_fiber_destroy_context(&fiber->context);
			fiber->context.status = ZEND_FIBER_STATUS_DEAD;
		}
	}
	if (CG(unclean_shutdown)) {
		drop_orphans();
		return;  // PHP drops the request's memory as it is
	}
	// What the lists hold goes before PHP counts what the request left: no
	// fiber runs any more, and a debug build reports the rest as lost.
	while (list_count(&idle) > 0) {
		OWN_OBJ(gone);
		uint32_t last = list_count(&idle) - 1;
		obj_move(&gone, &list_at(&idle, last));
		list_cut(&idle, last);
	}
	while (ready_len > 0) {
		OWN_OBJ(gone);
		obj_move(&gone, &list_at(&ready, ready_head));
		ready_head = (ready_head + 1) & (list_count(&ready) - 1);
		ready_len--;
	}
	handed_drop(0);
	release_orphans();
	list_drop(&idle);
	list_drop(&ready);
	request_forget(handoffs_left);
	request_forget(idle_low);
	request_forget(trim_at);
	request_forget(ready_head);
	request_forget(ready_len);
	request_forget(stack_deadline);
	drop_orphans();
}

void cairo_fibers_request_end(void)
{
	drop_orphans();
}

void cairo_fibers_startup(void)
{
	// A class declared in PHP gets a method written in C only from a
	// parent: Context::current() is called at every wait and by the app,
	// and written in PHP it cost a PHP call around the lines above.
	zend_class_entry ce;
	INIT_CLASS_ENTRY(ce, "Cairo\\Internal\\CurrentContext", current_context_methods);
	zend_class_entry *registered = zend_register_internal_class(&ce);
	registered->ce_flags |= ZEND_ACC_EXPLICIT_ABSTRACT_CLASS;
}
