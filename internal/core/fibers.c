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
#include "loop.h"
#include "worlds.h"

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

// All per thread, in the memory of its PHP request (cairo_fibers_request_end()
// forgets them once it has ended). Each list holds a reference to its fibers.
static __thread zend_fiber **idle;  // the last to idle is the first taken
static __thread uint32_t nidle, idle_cap;
static __thread uint32_t idle_low;  // the fewest that were idle since trim_at was set
static __thread int64_t trim_at;    // when cairo_fibers_trim() frees next; 0: nothing to free
static __thread zend_fiber **ready;  // a ring: the next to resume is at head
static __thread uint32_t ready_head, ready_len, ready_cap;
static __thread int64_t stack_deadline;  // cairo_stack_deadline()
// In libc's memory: what was kept for each fiber that was destroyed while
// bound, with its context, until release_orphans().
static __thread cairo_fiber_data *orphans;

static void fiber_error(const char *message)
{
	zend_string *name = zend_string_init(ZEND_STRL("FiberError"), 0);
	zend_class_entry *ce = zend_lookup_class(name);
	zend_string_release(name);
	zend_throw_error(ce, "%s", message);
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
	if (value != NULL) {
		ZVAL_COPY(&transfer.value, value);
	} else {
		ZVAL_NULL(&transfer.value);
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
	ZVAL_COPY_VALUE(ret, &transfer->value);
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

void cairo_fiber_suspend_asked(zval *ret)
{
	ZVAL_NULL(ret);
	zend_fiber *fiber = EG(active_fiber);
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
		zend_object *context = d->context;
		cairo_fiber_data_free(d);
		OBJ_RELEASE(context);  // can run PHP code, which finds the list in order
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
	zend_object *old = d->context;
	if (context != NULL) {
		GC_ADDREF(context);
	}
	d->context = context;
	if (old != NULL) {
		OBJ_RELEASE(old);
	}
}

bool cairo_fiber_bound(const zend_fiber_context *ctx)
{
	return bound_to(ctx) != NULL;
}

zend_fiber_context *cairo_fiber_owner(void)
{
	zend_fiber_context *ctx = EG(current_fiber_context);
	while (ctx != NULL && bound_to(ctx) == NULL && ctx != EG(main_fiber_context) && ctx->kind == zend_ce_fiber) {
		ctx = zend_fiber_from_context(ctx)->caller;
	}
	return ctx;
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
		zend_string *name = zend_string_init(ZEND_STRL("Cairo\\Context"), 0);
		zend_class_entry *ce = zend_lookup_class(name);
		zend_string_release(name);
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
		Z_PARAM_OBJECT_OF_CLASS_OR_NULL(fiber, zend_ce_fiber)
		Z_PARAM_OBJ_OR_NULL(context)
		Z_PARAM_LONG(request)
		Z_PARAM_OPTIONAL
		Z_PARAM_LONG(deadline)
	ZEND_PARSE_PARAMETERS_END();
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
	if (owner == EG(current_fiber_context) || context == NULL) {
		return 0;   // a fiber of the scheduler's parks, and its wait ends with its context
	}
	// A fiber that the app made, under a request's fiber: the deadline is
	// in that one's Cairo\Context.
	zval tick;
	ZVAL_UNDEF(&tick);
	zend_call_method_with_0_params(context, context->ce, NULL, "waittick", &tick);
	return Z_TYPE(tick) == IS_LONG && Z_LVAL(tick) != ZEND_LONG_MAX ? (int64_t)Z_LVAL(tick) : 0;
}

void cairo_stack_set_deadline(int64_t tick)
{
	stack_deadline = tick;
}

// Whether the list has room for one more fiber, growing it when it is full.
static bool idle_room(void)
{
	if (nidle < idle_cap) {
		return true;
	}
	if (idle_cap >= CAIRO_IDLE_MAX) {
		return false;
	}
	uint32_t cap = idle_cap == 0 ? 64 : 2 * idle_cap;
	idle = safe_erealloc(idle, cap, sizeof(*idle), 0);
	idle_cap = cap;
	return true;
}

int64_t cairo_fibers_trim(int64_t now)
{
	if (nidle <= CAIRO_IDLE_FLOOR || zend_fiber_switch_blocked()) {
		trim_at = 0;
		return -1;
	}
	if (trim_at == 0 || trim_at - now > CAIRO_IDLE_PERIOD) {  // or the clock was set back
		idle_low = nidle;
		trim_at = now + CAIRO_IDLE_PERIOD;
	}
	if (now < trim_at) {
		return trim_at - now;
	}
	// Those below idle_low sat here for the whole period. Ending a fiber
	// switches to it, so that its stack unwinds.
	uint32_t n = idle_low > CAIRO_IDLE_FLOOR ? (idle_low - CAIRO_IDLE_FLOOR + 1) / 2 : 0;
	zend_fiber **gone = n > 0 ? safe_emalloc(n, sizeof(*gone), 0) : NULL;
	if (n > 0) {
		memcpy(gone, idle, n * sizeof(*gone));
		nidle -= n;
		memmove(idle, idle + n, nidle * sizeof(*idle));
		for (uint32_t i = 0; i < n; i++) {
			OBJ_RELEASE(&gone[i]->std);
		}
		efree(gone);
	}
	if (nidle <= CAIRO_IDLE_FLOOR) {
		trim_at = 0;
		return -1;
	}
	idle_low = nidle;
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
	while (nidle > 0) {
		zend_fiber *fiber = idle[--nidle];  // with the list's reference
		if (nidle < idle_low) {
			idle_low = nidle;
		}
		if (EXPECTED(suspended(fiber))) {
			zval ret;
			set_context(&fiber->context, context);
			cairo_local_bind_fiber(&fiber->context, request);
			cairo_world_bind_fiber(&fiber->context, true);
			cairo_fiber_resume(fiber, job, &ret);
			zval_ptr_dtor(&ret);
			OBJ_RELEASE(&fiber->std);
			RETURN_TRUE;
		}
		OBJ_RELEASE(&fiber->std);
	}
	RETURN_FALSE;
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
	if (EG(exception) != NULL || (fiber->flags & ZEND_FIBER_FLAG_DESTROYED) || !idle_room()) {
		return;
	}
	GC_ADDREF(&fiber->std);
	idle[nidle++] = fiber;
	if (cairo_fiber_suspend(return_value) == FAILURE) {
		RETURN_THROWS();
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

void cairo_fibers_queue(zend_fiber *fiber)
{
	if (ready_len == ready_cap) {
		uint32_t cap = ready_cap == 0 ? 64 : ready_cap * 2;
		zend_fiber **ring = safe_emalloc(cap, sizeof(*ring), 0);
		for (uint32_t i = 0; i < ready_len; i++) {
			ring[i] = ready[(ready_head + i) & (ready_cap - 1)];
		}
		if (ready != NULL) {
			efree(ready);
		}
		ready = ring;
		ready_head = 0;
		ready_cap = cap;
	}
	GC_ADDREF(&fiber->std);
	ready[(ready_head + ready_len++) & (ready_cap - 1)] = fiber;
}

// cairo_ready(Fiber $fiber): void
// $fiber, which is suspended, runs again at the loop's next turn.
PHP_FUNCTION(cairo_ready)
{
	zval *fiber;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_OBJECT_OF_CLASS(fiber, zend_ce_fiber)
	ZEND_PARSE_PARAMETERS_END();
	cairo_fibers_queue((zend_fiber *)Z_OBJ_P(fiber));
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
	while (max-- > 0 && ready_len > 0) {
		zend_fiber *fiber = ready[ready_head];
		ready_head = (ready_head + 1) & (ready_cap - 1);
		ready_len--;
		if (EXPECTED(suspended(fiber))) {
			zval ret;
			cairo_loop_resumes();
			cairo_fiber_resume(fiber, NULL, &ret);
			zval_ptr_dtor(&ret);
		}
		OBJ_RELEASE(&fiber->std);
		if (UNEXPECTED(EG(exception) != NULL)) {
			RETURN_THROWS();
		}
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
	while (nidle > 0) {
		OBJ_RELEASE(&idle[--nidle]->std);
	}
	for (; ready_len > 0; ready_len--) {
		OBJ_RELEASE(&ready[ready_head]->std);
		ready_head = (ready_head + 1) & (ready_cap - 1);
	}
	release_orphans();
	if (idle != NULL) {
		efree(idle);
	}
	if (ready != NULL) {
		efree(ready);
	}
	cairo_fibers_request_end();
}

void cairo_fibers_request_end(void)
{
	idle = NULL;
	nidle = idle_cap = idle_low = 0;
	trim_at = 0;
	ready = NULL;
	ready_head = ready_len = ready_cap = 0;
	drop_orphans();
	stack_deadline = 0;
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
