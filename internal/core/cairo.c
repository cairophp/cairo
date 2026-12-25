// Cairo's bridge between Go and an embedded, thread-safe (ZTS) PHP.
//
// Cairo is its own PHP SAPI ("cairo", below): one boot thread runs the
// declare phase, then each PHP worker thread gets its own interpreter context
// (ts_resource) and runs the Cairo runtime script, which loops on
// cairo_next_event() and runs every request in its own Fiber.

#include <pthread.h>
#include <sched.h>
#include <limits.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>

#include <php.h>
#include <php_main.h>
#include <main/build-defs.h>
#include <SAPI.h>
#include <TSRM.h>
#include <zend_exceptions.h>
#include <zend_fibers.h>
#include <zend_observer.h>
#include <zend_extensions.h>
#include <zend_stream.h>
#include <php_network.h>
#include <ext/json/php_json.h>
#include <errno.h>
#include <fcntl.h>
#include <poll.h>
#include <unistd.h>
#include <php_variables.h>
#include <signal.h>
#include <time.h>
#include <ext/standard/php_fopen_wrappers.h>

#include "alloc_trim.h"
#include "cairo.h"
#include "channel.h"
#include "classic.h"
#include "cserve.h"
#include "module.h"
#include "extension.h"
#include "extra_modules.h"
#include "fixedmap.h"
#include "outbox.h"
#include "wire.h"
#include "sockets.h"
#include "offload.h"
#include "waitops.h"
#include "fiber_data.h"
#include "fiber_local.h"
#include "worlds.h"
#include "fiber_output.h"
#include "fibers.h"
#include "giveway.h"
#include "hardlimit.h"
#include "interrupt_throw.h"
#include "parked.h"
#include "opcache_times.h"
#include "startgate.h"
#include "switch_guard.h"
#include "_cgo_export.h"

// -1 is the boot thread (declare phase); 0..n-1 are worker threads.
static __thread int cairo_tid = -1;

int cairo_thread_id(void)
{
	return cairo_tid;
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_none, 0, 0, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_output_drop, 0, 0, 1)
	ZEND_ARG_INFO(0, level)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_spec, 0, 0, 1)
	ZEND_ARG_INFO(0, json)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_respond, 0, 0, 2)
	ZEND_ARG_INFO(0, id)
	ZEND_ARG_INFO(0, json)
	ZEND_ARG_INFO(0, body)
ZEND_END_ARG_INFO()

// cairo_info(): string (JSON: mode, server file, thread id)
PHP_FUNCTION(cairo_info)
{
	ZEND_PARSE_PARAMETERS_NONE();
	char *s = goCairoInfo(cairo_tid);
	RETVAL_STRING(s);
	free(s);
}

// cairo_spec(string $json): void. Declare phase: records the spec.
// Serve phase: checks this thread built the same spec as the boot thread.
PHP_FUNCTION(cairo_spec)
{
	char *json;
	size_t len;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_STRING(json, len)
	ZEND_PARSE_PARAMETERS_END();
	char *err = goCairoSpec(cairo_tid, json, (int)len);
	if (err == NULL) {
		return;
	}
	// An empty error is the thread that tries a reload: its declaration is not
	// the server's, which Go has noted, so it ends as exit() would, with no
	// error of PHP's in the log.
	if (err[0] == '\0') {
		zend_throw_unwind_exit();
	} else {
		zend_throw_exception(NULL, err, 0);
	}
	free(err);
}

// cairo_respond(int $id, string $json, string $body = ''): void. $json is
// the answer's metadata; $body, an HTTP response's body, goes to Go as raw
// bytes.
PHP_FUNCTION(cairo_respond)
{
	zend_long id;
	char *json, *body = NULL;
	size_t len, blen = 0;
	ZEND_PARSE_PARAMETERS_START(2, 3)
		Z_PARAM_LONG(id)
		Z_PARAM_STRING(json, len)
		Z_PARAM_OPTIONAL
		Z_PARAM_STRING(body, blen)
	ZEND_PARSE_PARAMETERS_END();
	if (len > INT_MAX || blen > INT_MAX) {
		zend_value_error("cairo_respond(): the answer is larger than 2 GB");
		RETURN_THROWS();
	}
	if (cairo_answer(id, json, len, body, blen) != 0) {
		zend_throw_error(NULL, "cairo_respond(): no memory for the answer");
		RETURN_THROWS();
	}
}

// cairo_retire(string $reason): void. Asks Go to replace this request thread
// with a fresh one; Go then sends a "retire" event, after which the thread
// finishes the requests it holds and exits.
PHP_FUNCTION(cairo_retire)
{
	char *reason;
	size_t len;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_STRING(reason, len)
	ZEND_PARSE_PARAMETERS_END();
	goThreadRetire(cairo_tid, reason, (int)len);
}

// cairo_go_call(string $op, array $args): array. Runs a Go operation on
// this thread, outside a fiber; returns ['result' => ...] or ['error' => ...].
ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_go_call, 0, 0, 2)
	ZEND_ARG_INFO(0, op)
	ZEND_ARG_INFO(0, args)
ZEND_END_ARG_INFO()

PHP_FUNCTION(cairo_go_call)
{
	zend_string *name;
	HashTable *args;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_STR(name)
		Z_PARAM_ARRAY_HT(args)
	ZEND_PARSE_PARAMETERS_END();
	smart_str encoded = {0};
	if (cairo_wire_encode(args, &encoded) == FAILURE) {
		smart_str_free(&encoded);
		RETURN_THROWS();
	}
	if (ZSTR_LEN(encoded.s) > INT_MAX || ZSTR_LEN(name) > INT_MAX) {
		smart_str_free(&encoded);
		zend_value_error("cairo_go_call(): the arguments are larger than 2 GB");
		RETURN_THROWS();
	}
	// An answer that fits is written here, and a longer one comes in
	// memory of its own (goCall in goops.go).
	char small[256];
	int n = 0;
	char *res = goCall(ZSTR_VAL(name), (int)ZSTR_LEN(name), ZSTR_VAL(encoded.s), (int)ZSTR_LEN(encoded.s),
		small, (int)sizeof(small), &n);
	smart_str_free(&encoded);
	int ok = cairo_wire_decode(res != NULL ? res : small, n < 0 ? 0 : (size_t)n, return_value);
	free(res);
	if (ok == FAILURE) {
		zend_throw_exception(NULL, "cairo: malformed answer from Go", 0);
		RETURN_THROWS();
	}
}

// cairo_request_over(int $id): void. Request $id's PHP on this thread is
// over, with what ran after its answer (cairo_request_over() in
// extension.h).
PHP_FUNCTION(cairo_request_over)
{
	zend_long id;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(id)
	ZEND_PARSE_PARAMETERS_END();
	if (id <= 0) {
		// 0 would free the thread's slot whoever holds it.
		zend_argument_value_error(1, "must be the id of a request");
		RETURN_THROWS();
	}
	cairo_request_over((int64_t)id);
}

PHP_FUNCTION(cairo_guard);
PHP_FUNCTION(cairo_next_event);
PHP_FUNCTION(cairo_stuck);
PHP_FUNCTION(cairo_hold_calls);

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_retire, 0, 0, 1)
	ZEND_ARG_INFO(0, reason)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_request_over, 0, 0, 1)
	ZEND_ARG_INFO(0, id)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_next_event, 0, 0, 1)
	ZEND_ARG_INFO(0, idle)
	ZEND_ARG_INFO(0, turn)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_run_script, 0, 0, 1)
	ZEND_ARG_INFO(0, file)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_guard, 0, 0, 1)
	ZEND_ARG_INFO(0, fn)
ZEND_END_ARG_INFO()

static const zend_function_entry cairo_functions[] = {
	PHP_FE(cairo_info, arginfo_cairo_none)
	PHP_FE(cairo_spec, arginfo_cairo_spec)
	PHP_FE(cairo_next_event, arginfo_cairo_next_event)
	PHP_FE(cairo_stuck, arginfo_cairo_none)
	PHP_FE(cairo_cli_script, arginfo_cairo_none)
	PHP_FE(cairo_thread_again, arginfo_cairo_none)
	PHP_FE(cairo_cserve, arginfo_cairo_none)
	PHP_FE(cairo_thread_checked, arginfo_cairo_none)
	PHP_FE(cairo_thread_check_passed, arginfo_cairo_none)
	PHP_FE(cairo_hold_calls, arginfo_cairo_none)
	PHP_FE(cairo_run_script, arginfo_cairo_run_script)
	PHP_FE(cairo_respond, arginfo_cairo_respond)
	PHP_FE(cairo_retire, arginfo_cairo_retire)
	PHP_FE(cairo_request_over, arginfo_cairo_request_over)
	PHP_FE(cairo_wait_socket, arginfo_cairo_wait_socket)
	PHP_FE(cairo_wait_sockets, arginfo_cairo_wait_sockets)
	PHP_FE(cairo_wake_socket, arginfo_cairo_wake_socket)
	PHP_FE(cairo_wait_here, arginfo_cairo_wait_here)
	PHP_FE(cairo_offload_send, arginfo_cairo_offload_send)
	PHP_FE(cairo_offload_done, arginfo_cairo_offload_done)
	PHP_FE(cairo_fiber_call, arginfo_cairo_fiber_call)
	PHP_FE(cairo_op_cancel, arginfo_cairo_op_cancel)
	PHP_FE(cairo_go_call, arginfo_cairo_go_call)
	PHP_FE(cairo_guard, arginfo_cairo_guard)
	PHP_FE(cairo_local_register, arginfo_cairo_local_register)
	PHP_FE(cairo_local_ini, arginfo_cairo_local_ini)
	PHP_FE(cairo_fiber_context, arginfo_cairo_fiber_context)
	PHP_FE(cairo_fiber_bind, arginfo_cairo_fiber_bind)
	PHP_FE(cairo_fiber_reuse, arginfo_cairo_fiber_reuse)
	PHP_FE(cairo_fiber_idle, arginfo_cairo_fiber_idle)
	PHP_FE(cairo_fiber_alone, arginfo_cairo_none)
	PHP_FE(cairo_fiber_buffers, arginfo_cairo_none)
	PHP_FE(cairo_output_drop, arginfo_cairo_output_drop)
	PHP_FE(cairo_ready, arginfo_cairo_ready)
	PHP_FE(cairo_run_ready, arginfo_cairo_run_ready)
	PHP_FE(cairo_park, arginfo_cairo_park)
	PHP_FE(cairo_give_way, arginfo_cairo_give_way)
	PHP_FE(cairo_keep_turn, arginfo_cairo_keep_turn)
	PHP_FE(cairo_wake, arginfo_cairo_wake)
	PHP_FE(cairo_parked, arginfo_cairo_parked)
	PHP_FE(cairo_parked_under, arginfo_cairo_parked_under)
	PHP_FE(cairo_local_end, arginfo_cairo_local_end)
	PHP_FE(cairo_world_new, arginfo_cairo_world_new)
	PHP_FE(cairo_world_keep, arginfo_cairo_world_keep)
	PHP_FE(cairo_world_free, arginfo_cairo_world)
	PHP_FE(cairo_world_enter, arginfo_cairo_world)
	PHP_FE_END
};

// ---- Per-fiber engine state -----------------------------------------------
//
// Some PHP code switches the engine's error mode for the length of a call:
// PDO's constructor turns warnings into PDOException while it connects. With
// hooks, that call can suspend its fiber, and the mode, a per-thread global,
// would leak into whichever fiber runs next (and be "restored" wrongly
// later). Cairo keeps the mode per fiber (cairo_fiber_state in fiber_data.h)
// and swaps it on every fiber switch.

static void cairo_fiber_switch(zend_fiber_context *from, zend_fiber_context *to)
{
	if (from == EG(main_fiber_context)) {
		cairo_giveway_turn();
	}
	if (from->status != ZEND_FIBER_STATUS_DEAD) {
		cairo_fiber_data *d = cairo_fiber_data_for(from);
		if (d != NULL) {
			d->state.error_handling = EG(error_handling);
			d->state.exception_class = EG(exception_class);
		}
	}
	cairo_fiber_data *next = cairo_fiber_data_of(to);
	if (next != NULL) {
		EG(error_handling) = next->state.error_handling;
		EG(exception_class) = next->state.exception_class;
	} else if (to->status == ZEND_FIBER_STATUS_INIT) {
		// A new fiber starts with PHP's normal error handling.
		EG(error_handling) = EH_NORMAL;
		EG(exception_class) = NULL;
	}
}

// --- Hard stop at the deadline ---------------------------------------------
//
// Code that never suspends its fiber (a CPU loop) cannot see the deadline
// through Go. When a request's deadline passes, Go calls cairo_interrupt()
// for its thread every few milliseconds until PHP answers. It raises the
// thread's VM interrupt flag, and at the next safe point (a loop back-edge or
// a call) the engine runs cairo_on_interrupt in whatever fiber is running.
// Cairo\Internal\interrupt() says whether that fiber's request is past its
// deadline, not yet answered, and running user code (not Cairo's runtime).
// If so, the code is told once, with Context\DeadlineExceeded, so it can
// clean up: here, unless a wait of its own has thrown the exception since the
// deadline passed (cairo_on_throw()), which is the same news. If the code
// catches it and carries on, CAIRO_STOP_GRACE after it was told the fiber is
// unwound the way exit() does it (catch and finally blocks are skipped,
// destructors run), and cairo_guard(), around the handler and each async()
// task, turns the unwind back into Context\DeadlineExceeded for the runtime.
// A fiber that the app made (new Fiber) is stopped as the code that resumed
// it would be (cairo_fiber_owner()): the unwind ends it and goes on in that
// code, up to its guard.

typedef struct {
#if PHP_VERSION_ID >= 80200
	_Atomic(zend_atomic_bool *) vm_interrupt;
#else
	_Atomic(volatile zend_bool *) vm_interrupt;
#endif
	atomic_bool poked;   // by cairo_interrupt(): a deadline has passed
	atomic_bool busy;    // held by whoever writes through vm_interrupt, and by the thread while it takes the pointer away
} cairo_thread_slot;

static cairo_thread_slot cairo_slots[CAIRO_MAX_THREADS];
static void (*cairo_prev_interrupt)(zend_execute_data *execute_data);
static void (*cairo_prev_throw)(zend_object *exception);

// The time code has to clean up once it was told. Go interrupts every 50 ms
// (interruptEvery in dispatch.go): the interrupt after the one that told the
// code, or that found it told, is the one that unwinds.
#define CAIRO_STOP_GRACE 40000000
// A wait can end a moment before the deadline as this thread has it: its
// timer is Go's, or it is a shorter one of the code's own that ended just then.
#define CAIRO_TOLD_SLACK 1000000

static int64_t cairo_monotonic(void)
{
	struct timespec now;
	clock_gettime(CLOCK_MONOTONIC, &now);
	return (int64_t)now.tv_sec * 1000000000 + now.tv_nsec;
}

static void cairo_interrupt_register(void)
{
	if (cairo_tid >= 0 && cairo_tid < CAIRO_MAX_THREADS) {
		atomic_store(&cairo_slots[cairo_tid].poked, false);
		atomic_store(&cairo_slots[cairo_tid].vm_interrupt, &EG(vm_interrupt));
	}
}

// The flag is in the thread's own globals, which the thread frees when it
// ends: another thread that has read the pointer must have written through
// it before the thread goes on to that. Held for two instructions.
static void cairo_slot_lock(cairo_thread_slot *slot)
{
	while (atomic_exchange(&slot->busy, true)) {
		sched_yield();
	}
}

static void cairo_interrupt_unregister(void)
{
	if (cairo_tid >= 0 && cairo_tid < CAIRO_MAX_THREADS) {
		cairo_slot_lock(&cairo_slots[cairo_tid]);
		atomic_store(&cairo_slots[cairo_tid].vm_interrupt, NULL);
		atomic_store(&cairo_slots[cairo_tid].busy, false);
	}
}

void cairo_thread_adopt(int tid)
{
	cairo_tid = tid;
	cairo_interrupt_register();
}

void cairo_thread_leave(void)
{
	cairo_interrupt_unregister();
}

// Has thread tid run cairo_on_interrupt at its next safe point. Called from
// any thread.
void cairo_vm_interrupt(int tid)
{
	if (tid < 0 || tid >= CAIRO_MAX_THREADS) {
		return;
	}
	cairo_slot_lock(&cairo_slots[tid]);
#if PHP_VERSION_ID >= 80200
	zend_atomic_bool *flag = atomic_load(&cairo_slots[tid].vm_interrupt);
	if (flag != NULL) {
		zend_atomic_bool_store(flag, true);
	}
#else
	volatile zend_bool *flag = atomic_load(&cairo_slots[tid].vm_interrupt);
	if (flag != NULL) {
		*flag = 1;
	}
#endif
	atomic_store(&cairo_slots[tid].busy, false);
}

// Called from any goroutine.
void cairo_interrupt(int tid)
{
	if (tid < 0 || tid >= CAIRO_MAX_THREADS) {
		return;
	}
	atomic_store(&cairo_slots[tid].poked, true);
	cairo_vm_interrupt(tid);
}

// The running fiber's Cairo state, or that of the thread's own stack, where
// a classic request runs; created when missing.
static cairo_fiber_state *cairo_current_fiber_state(void)
{
	if (EG(current_fiber_context) == NULL) {
		return NULL;
	}
	cairo_fiber_data *d = cairo_fiber_data_for(EG(current_fiber_context));
	return d != NULL ? &d->state : NULL;
}

// The state of the fiber whose request the running code belongs to
// (cairo_fiber_owner()): a handler's guards are counted there, also while a
// fiber that the app made runs under it. That one has switched away, so it
// has its state.
static cairo_fiber_state *cairo_owner_state(void)
{
	zend_fiber_context *owner = cairo_fiber_owner();
	if (owner == NULL || owner == EG(current_fiber_context)) {
		return cairo_current_fiber_state();
	}
	cairo_fiber_data *d = cairo_fiber_data_of(owner);
	return d != NULL ? &d->state : NULL;
}

void cairo_throw_deadline(void)
{
	// Interned for the request: an autoloader that loads the class may keep
	// the name (a frame of the exception's trace), which lives on after it.
	zend_string *name = zend_string_init_interned("Cairo\\Context\\DeadlineExceeded", sizeof("Cairo\\Context\\DeadlineExceeded") - 1, 0);
	zend_class_entry *ce = zend_lookup_class(name);
	zend_throw_exception(ce != NULL ? ce : zend_ce_exception, "context deadline exceeded", 0);
}

// The deadline that the running fiber should stop for, on hrtime()'s clock,
// or 0: Cairo\Internal\interrupt($file). Without the runtime (a request
// served in C), the request on the thread's own stack stops once its deadline
// has passed.
static int64_t cairo_should_stop(void)
{
	if (zend_hash_str_find_ptr(EG(function_table), "cairo\\internal\\interrupt", sizeof("cairo\\internal\\interrupt") - 1) == NULL) {
		int64_t at = cairo_stack_deadline();
		return at != 0 && cairo_monotonic() >= at ? at : 0;
	}
	zend_string *file = zend_get_executed_filename_ex();
	zval fn, ret, arg;
	ZVAL_STRING(&fn, "Cairo\\Internal\\interrupt");
	if (file != NULL) {
		ZVAL_STR_COPY(&arg, file);
	} else {
		ZVAL_NULL(&arg);
	}
	ZVAL_UNDEF(&ret);
	int64_t deadline = call_user_function(NULL, NULL, &fn, &ret, 1, &arg) == SUCCESS
		&& EG(exception) == NULL && Z_TYPE(ret) == IS_LONG ? Z_LVAL(ret) : 0;
	zval_ptr_dtor(&fn);
	zval_ptr_dtor(&arg);
	zval_ptr_dtor(&ret);
	return deadline;
}

// PHP calls this for every exception that is thrown. The fiber notes when
// Context\DeadlineExceeded was: whatever threw it (a wait that the deadline
// ended, a call that waits after it, the interrupt), the code has been told.
static void cairo_on_throw(zend_object *exception)
{
	if (exception != NULL && zend_string_equals_literal(exception->ce->name, "Cairo\\Context\\DeadlineExceeded")) {
		cairo_fiber_state *st = cairo_owner_state();
		if (st != NULL) {
			st->told = cairo_monotonic();
		}
	}
	if (cairo_prev_throw != NULL) {
		cairo_prev_throw(exception);
	}
}

// The code of st is past its request's deadline: tells it, once, and unwinds
// it when it has gone on for CAIRO_STOP_GRACE since.
static void cairo_stop(cairo_fiber_state *st, int64_t deadline)
{
	int64_t now = cairo_monotonic();
	if (st->stopped < deadline && st->told < deadline - CAIRO_TOLD_SLACK) {
		st->stopped = now;
		cairo_throw_deadline();
		return;
	}
	if (st->stopped < deadline) {
		st->stopped = st->told;   // a wait has told it since the deadline passed
	}
	if (now - st->stopped < CAIRO_STOP_GRACE) {
		return;   // Go interrupts again
	}
	if (st->guards > 0) {
		st->unwound = true;
		zend_throw_unwind_exit();
	} else {
		cairo_throw_deadline();   // no guard would end an unwind here
	}
}

static void cairo_on_interrupt(zend_execute_data *execute_data)
{
	cairo_switch_fatal();
	if (cairo_tid >= 0 && cairo_tid < CAIRO_MAX_THREADS && EG(active_fiber) != NULL && EG(exception) == NULL) {
		cairo_extensions_interrupt(cairo_tid);
	}
	// Outside any fiber too: a classic request runs on the thread's own stack.
	if (cairo_tid >= 0 && cairo_tid < CAIRO_MAX_THREADS && EG(exception) == NULL
		&& atomic_exchange(&cairo_slots[cairo_tid].poked, false)) {
		cairo_fiber_state *st = cairo_owner_state();
		int64_t deadline = st != NULL ? cairo_should_stop() : 0;
		if (deadline != 0) {
			cairo_stop(st, deadline);
		}
	}
	if (cairo_prev_interrupt != NULL) {
		cairo_prev_interrupt(execute_data);
	}
	if (EG(exception) != NULL) {
		cairo_thrown_at_interrupt();
	}
}

// cairo_guard(callable $fn): mixed calls $fn; an unwind started at the
// deadline ends here and becomes Context\DeadlineExceeded.
PHP_FUNCTION(cairo_guard)
{
	zend_fcall_info fci;
	zend_fcall_info_cache fcc;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_FUNC(fci, fcc)
	ZEND_PARSE_PARAMETERS_END();
	cairo_fiber_state *st = cairo_current_fiber_state();
	if (st != NULL) {
		st->guards++;
	}
	fci.retval = return_value;
	zend_call_function(&fci, &fcc);
	if (st != NULL) {
		st->guards--;
		if (st->guards == 0 && st->unwound && EG(exception) != NULL && zend_is_unwind_exit(EG(exception))) {
			st->unwound = false;
			zend_clear_exception();
			zval_ptr_dtor(return_value);
			ZVAL_NULL(return_value);
			cairo_throw_deadline();
		}
		if (st->guards == 0) {
			// The guarded handler is over; the runtime may run the next
			// request in this same fiber, which starts unstopped.
			st->stopped = 0;
			st->unwound = false;
		}
	}
}

// Serves the thread's call in C, guarded as cairo_guard() guards a handler:
// at the deadline the request is stopped, then unwound (cserve.h).
static void cairo_serve_in_c(const cairo_cserver *server)
{
	cairo_fiber_state *st = cairo_current_fiber_state();
	if (st != NULL) {
		st->guards++;
	}
	zend_try {
		server->serve();
	} zend_end_try();
	if (st != NULL) {
		st->guards--;
		st->stopped = 0;
		st->unwound = false;
	}
}

// Module startup: the extensions install their hooks here, once, before any
// worker thread copies the function table.
static void cairo_opcache_disguise(void);

static PHP_MINIT_FUNCTION(cairo)
{
	cairo_opcache_disguise();
	// First: the extensions and the core's files below all use the one
	// reserved pointer it takes.
	if (cairo_fiber_data_startup() == FAILURE) {
		zend_error(E_CORE_WARNING, "cairo: the %d reserved pointers of PHP are all taken by extensions that started before", ZEND_MAX_RESERVED_RESOURCES);
		return FAILURE;
	}
	if (cairo_extensions_startup() == FAILURE) {
		return FAILURE;
	}
	cairo_fiber_local_startup();
	cairo_worlds_startup();
	cairo_fiber_output_startup();
	cairo_fibers_startup();
	cairo_channel_startup();
	zend_observer_fiber_switch_register(cairo_fiber_switch);
	cairo_prev_interrupt = zend_interrupt_function;
	zend_interrupt_function = cairo_on_interrupt;
	cairo_prev_throw = zend_throw_exception_hook;
	zend_throw_exception_hook = cairo_on_throw;
	return SUCCESS;
}

static PHP_RSHUTDOWN_FUNCTION(cairo)
{
	cairo_fibers_shutdown();
	// The stacks of the fibers that still waited are freed: what the thread
	// kept on them is forgotten before anything else runs (extension.h).
	cairo_sockets_forget_waits();
	cairo_parked_shutdown();
	cairo_extensions_stacks_freed();
	cairo_extensions_request_shutdown();
	// No fiber is left: what the thread kept for them in the request's
	// memory is freed, not left for PHP to find when it frees the rest.
	cairo_local_shutdown();
	cairo_worlds_shutdown();
	cairo_parked_shutdown();   // the tables of a wait since then: a destructor can wait
	cairo_sockets_shutdown();
	return SUCCESS;
}

zend_module_entry cairo_module_entry = {
	STANDARD_MODULE_HEADER,
	"cairo",
	cairo_functions,
	PHP_MINIT(cairo), NULL, NULL, PHP_RSHUTDOWN(cairo), NULL,
	"0.1.0-dev",
	STANDARD_MODULE_PROPERTIES
};

// --- The cairo SAPI ---------------------------------------------------------
//
// Cairo is its own SAPI (PHP_SAPI is "cairo"), adapted from PHP's embed SAPI
// and FrankenPHP: the boot thread starts PHP and runs the declare phase, and
// each worker thread runs one long PHP request (cairo_thread_run). Requests
// never reach PHP through the SAPI; Go hands them to the runtime script.

void cairo_shared_ini_defaults(HashTable *configuration_hash)
{
#if PHP_VERSION_ID >= 80600
	// PHP 8.6 (8.6.0 and 8.6.1) starts every fiber with php.ini's
	// error_reporting, and with none set that is 0, which silences every
	// error of the fiber (with no php.ini, `php -n`, a fiber's
	// error_reporting() is 0). Its default is E_ALL, so say so.
	char all[16];
	int n = snprintf(all, sizeof(all), "%d", E_ALL);
	zval v;
	ZVAL_NEW_STR(&v, zend_string_init(all, (size_t)n, 1));
	zend_hash_str_update(configuration_hash, "error_reporting", sizeof("error_reporting") - 1, &v);
#else
	(void)configuration_hash;
#endif
}

// Defaults a php.ini may override (lowest precedence).
static void cairo_ini_defaults(HashTable *configuration_hash)
{
	cairo_shared_ini_defaults(configuration_hash);
	static const char *defaults[][2] = {
		{"html_errors", "0"},
		{"implicit_flush", "0"},   // a flush is a call into an extension, when one streams an answer
		{"output_buffering", "0"},
		{"register_argc_argv", "0"},   // PHP 8.5 deprecates argv from the query string
		{"display_errors", "0"},   // errors go to the log (below), once
		{"log_errors", "1"},
		// mysqlnd counts every packet under one lock of the process, which the
		// PHP threads of a server then queue for (a page of three queries on
		// four threads: 594 to 445 us of CPU).
		{"mysqlnd.collect_statistics", "0"},
#ifdef HAVE_JIT
		// PHP 8.4 turned opcache's JIT off by default; a long-lived server
		// gains from it (Laravel isolated +12%, a real GET +5 to 12%).
#if PHP_VERSION_ID >= 80400
		// "tracing" (1254) without its second digit, the locals that a trace
		// keeps in registers: PHP 8.4's JIT does not store them when a
		// function of PHP's own throws inside the trace, and the catch reads
		// what a local held before, or finds it unset (php/php-src#24445).
		// The server's pages cost the same without (within 1% of CPU on a
		// plain, a Laravel and a Symfony page).
		{"opcache.jit", "1054"},
#else
		{"opcache.jit", "tracing"},
#endif
		{"opcache.jit_buffer_size", "64M"},
#endif
	};
	for (size_t i = 0; i < sizeof(defaults) / sizeof(defaults[0]); i++) {
		zval v;
		ZVAL_NEW_STR(&v, zend_string_init(defaults[i][1], strlen(defaults[i][1]), 1));
		zend_hash_str_update(configuration_hash, defaults[i][0], strlen(defaults[i][0]), &v);
	}
}

// Settings no php.ini may change: each worker thread is one PHP request that
// lasts as long as the server, so PHP's own time limits would end it. Request
// deadlines are Cairo's (Middleware::timeout()). opcache's huge code pages
// would remap the binary's code, Go's runtime with it, while Go's threads
// run: Cairo moves its code itself (hugecode.c, --huge-pages).
static const char cairo_forced_ini[] =
	"max_execution_time=0\n"
	"max_input_time=-1\n"
	"opcache.huge_code_pages=0\n";

static size_t cairo_ub_write(const char *str, size_t len)
{
	const cairo_cserver *cs = cairo_cserving();
	if (cs != NULL) {
		return cs->write(str, len);
	}
	// Output outside an output buffer is an extension's, when one answers a
	// request with it, and goes to stdout otherwise, as with the CLI.
	if (cairo_extensions_output(str, len)) {
		return len;
	}
	size_t done = 0;
	while (done < len) {
		ssize_t n = write(STDOUT_FILENO, str + done, len - done);
		if (n <= 0) {
			if (n < 0 && errno == EINTR) {
				continue;
			}
			break;
		}
		done += (size_t)n;
	}
	return len;
}

static void cairo_flush(void *server_context)
{
	const cairo_cserver *cs = cairo_cserving();
	if (cs != NULL) {
		cs->flush();
		return;
	}
	cairo_extensions_flush();
}

static int cairo_deactivate(void)
{
	const cairo_cserver *cs = cairo_cserving();
	if (cs != NULL) {
		cs->closed();
	}
	return SUCCESS;
}

static int cairo_send_headers(sapi_headers_struct *headers)
{
	const cairo_cserver *cs = cairo_cserving();
	return cs != NULL ? cs->send_headers(headers) : SAPI_HEADER_DO_SEND;
}

static size_t cairo_read_post(char *buf, size_t len)
{
	const cairo_cserver *cs = cairo_cserving();
	return cs != NULL ? cs->read_post(buf, len) : 0;
}

static void cairo_send_header(sapi_header_struct *sapi_header, void *server_context)
{
}

static char *cairo_read_cookies(void)
{
	const cairo_cserver *cs = cairo_cserving();
	return cs != NULL ? cs->read_cookies() : NULL;
}

static void cairo_register_variables(zval *track_vars_array)
{
	const cairo_cserver *cs = cairo_cserving();
	if (cs != NULL) {
		cs->register_variables(track_vars_array);
		return;
	}
	// A script never sees the environment in $_SERVER (Superglobals::fill()
	// leaves it out, as PHP-FPM's clear_env does), and once the declaration
	// is checked nothing else reads it there: copying all of it at each
	// classic request was 6% of a request.
	if (cairo_classic_checked()) {
		return;
	}
	php_import_environment_variables(track_vars_array);
}

// PHP's log lines (errors, warnings, error_log()) go to Cairo's logger,
// unless the error_log setting names a file.
static void cairo_log_message(const char *message, int syslog_type)
{
	goPHPLog(cairo_tid, (char *)message, syslog_type);
}

// ---- Opcache ------------------------------------------------------------------
//
// Cairo loads opcache (built as opcache.so next to PHP before PHP 8.5, built
// in from 8.5, or before 8.5 by the patch of scripts/build-static.sh, which
// defines HAVE_OPCACHE) unless CAIRO_OPCACHE=0 or php.ini already loads it. Opcache only starts under the SAPIs it knows,
// and checks the name once, while Zend extensions start; so the SAPI goes by
// "cli-server" for that moment (from the cairo module's MINIT, which runs just
// before) and gets its own name back afterwards. PHP_SAPI and php_sapi_name()
// keep reporting "cairo".

#if PHP_VERSION_ID >= 80500 || defined(HAVE_OPCACHE)
#define CAIRO_OPCACHE_BUILT_IN 1
#endif

static const char *cairo_sapi_name;
static char *cairo_ini_entries;

static bool cairo_opcache_wanted(void)
{
	const char *env = getenv("CAIRO_OPCACHE");
	if (env != NULL && (strcmp(env, "0") == 0 || strcasecmp(env, "off") == 0 || strcasecmp(env, "false") == 0)) {
		return false;
	}
#ifdef CAIRO_OPCACHE_BUILT_IN
	return true;
#else
	return access(PHP_EXTENSION_DIR "/opcache.so", R_OK) == 0;
#endif
}

static void cairo_opcache_disguise(void)
{
	if (cairo_sapi_name == NULL && cairo_ini_entries != NULL) {
		cairo_sapi_name = sapi_module.name;
		sapi_module.name = "cli-server";
	}
}

static void cairo_opcache_restore(void)
{
	if (cairo_sapi_name != NULL) {
		sapi_module.name = (char *)cairo_sapi_name;
		cairo_sapi_name = NULL;
	}
}

// Module startup registers the cairo module (and its functions), like any
// PHP extension, with opcache added to the INI entries when wanted.
static int cairo_sapi_startup(sapi_module_struct *sapi)
{
	if (cairo_opcache_wanted()) {
		// Cairo's fixed settings, plus opcache. INI entries are parsed
		// like php.ini lines, so zend_extension= loads it; a php.ini that loads
		// it too only gets a warning.
		const char *base = sapi->ini_entries != NULL ? sapi->ini_entries : "";
#ifdef CAIRO_OPCACHE_BUILT_IN
		const char *add = "";   // built in: only the SAPI name below is needed
#else
		const char *add = "zend_extension=" PHP_EXTENSION_DIR "/opcache.so\n";
#endif
		cairo_ini_entries = malloc(strlen(base) + strlen(add) + 1);
		if (cairo_ini_entries != NULL) {
			strcpy(cairo_ini_entries, base);
			strcat(cairo_ini_entries, add);
			sapi->ini_entries = cairo_ini_entries;
		}
	}
	cairo_extra_modules_hook();
	// opcache maps its shared memory in there, at an address it picked.
	cairo_fixedmap_guard(1);
	int rc = php_module_startup(sapi, &cairo_module_entry);
	cairo_fixedmap_guard(0);
	cairo_opcache_restore();
	cairo_startgate_init();
	return rc;
}

static sapi_module_struct cairo_sapi_module = {
	"cairo",                      /* name */
	"Cairo",                      /* pretty name */

	cairo_sapi_startup,           /* startup */
	php_module_shutdown_wrapper,  /* shutdown */

	NULL,                         /* activate */
	cairo_deactivate,             /* deactivate */

	cairo_ub_write,               /* unbuffered write */
	cairo_flush,                  /* flush */
	NULL,                         /* get uid */
	NULL,                         /* getenv */

	php_error,                    /* error handler */

	NULL,                         /* header handler */
	cairo_send_headers,           /* send headers handler */
	cairo_send_header,            /* send header handler */

	cairo_read_post,              /* read POST data */
	cairo_read_cookies,           /* read Cookies */

	cairo_register_variables,     /* register server variables */
	cairo_log_message,            /* log message */
	NULL,                         /* get request time */
	NULL,                         /* child terminate */

	STANDARD_SAPI_MODULE_PROPERTIES
};

static int run_file(const char *file)
{
	zend_file_handle fh;
	zend_stream_init_filename(&fh, file);
	bool ok = php_execute_script(&fh);
	zend_destroy_file_handle(&fh);
	// PHP reports a script that exit() ended as one that failed, and a fatal
	// error or an uncaught exception sets the status to 255: a failure with
	// status 0 is exit(0), with which Symfony's front controller ends once
	// its runner returns.
	if (!ok && EG(exit_status) != 0) {
		return -1;
	}
	return EG(exit_status);
}

// cairo_entries is the INI entries of the server: ini (a cairo.yml's ini
// settings), then the forced ones, which come last so that no setting
// changes them. NULL when the memory is not there.
static char *cairo_entries(const char *ini)
{
	size_t n = strlen(ini), m = sizeof(cairo_forced_ini);
	char *entries = malloc(n + m);
	if (entries != NULL) {
		memcpy(entries, ini, n);
		memcpy(entries + n, cairo_forced_ini, m);
	}
	return entries;
}

// cairo_boot starts PHP (module startup, then a request on this thread for
// the declare phase) and runs the runtime script. php_ini is a php.ini path
// (file or directory), or NULL to search the usual places, unless no_ini
// reads none. ini is php.ini lines that come after the file's.

int cairo_boot(const char *runtime_file, const char *php_ini, bool no_ini, const char *ini)
{
	static char *argv[] = {"cairo", NULL};
	// Sockets whose peer went away must not kill the process.
	signal(SIGPIPE, SIG_IGN);
#ifdef ZTS
	php_tsrm_startup();
#endif
	zend_signal_startup();
	sapi_startup(&cairo_sapi_module);   // clears ini_entries; set them after

	cairo_sapi_module.ini_defaults = cairo_ini_defaults;
	// PHP reads the entries for as long as it runs: they are never freed.
	cairo_sapi_module.ini_entries = cairo_entries(ini);
	if (cairo_sapi_module.ini_entries == NULL) {
		return -1;
	}
	cairo_sapi_module.php_ini_ignore_cwd = 1;
	cairo_sapi_module.php_ini_ignore = no_ini;
	if (php_ini != NULL && php_ini[0] != '\0') {
		cairo_sapi_module.php_ini_path_override = strdup(php_ini);
	}
	cairo_sapi_module.executable_location = argv[0];

	if (cairo_sapi_module.startup(&cairo_sapi_module) == FAILURE) {
		return -1;
	}
	cairo_opcache_thread();   // the declare phase compiles the app's files first
	SG(options) |= SAPI_OPTION_NO_CHDIR;
	SG(request_info).argc = 1;
	SG(request_info).argv = argv;
	if (php_request_startup() == FAILURE) {
		php_module_shutdown();
		return -1;
	}
	cairo_signals_onstack();
	SG(headers_sent) = 1;
	SG(request_info).no_headers = 1;
	php_register_variable("PHP_SELF", "-", NULL);

	cairo_tid = -1;
	return run_file(runtime_file);
}

// PHP's signal layer (zend_signal) installs handlers without SA_ONSTACK
// and passes signals it does not use on to the handler it replaced, which is
// Go's. Go's handlers must run on the alternate signal stack and abort
// otherwise; Go's CPU profiler (SIGPROF) hit that. Handlers keep their
// function and only gain SA_ONSTACK. Signals are process-wide, and
// zend_signal installs its handlers once (it leaves a handler that is already
// its own), so after the first PHP request startup there is nothing to change:
// the other startups, one per request in classic mode, skip the 8 reads.
void cairo_signals_onstack(void)
{
	static atomic_bool done;
	if (atomic_load_explicit(&done, memory_order_acquire)) {
		return;
	}
	static const int sigs[] = {SIGPROF, SIGHUP, SIGINT, SIGQUIT, SIGTERM, SIGUSR1, SIGUSR2, SIGALRM};
	for (size_t i = 0; i < sizeof(sigs) / sizeof(sigs[0]); i++) {
		struct sigaction sa;
		if (sigaction(sigs[i], NULL, &sa) != 0 || (sa.sa_flags & SA_ONSTACK)
			|| sa.sa_handler == SIG_DFL || sa.sa_handler == SIG_IGN) {
			continue;
		}
		sa.sa_flags |= SA_ONSTACK;
		sigaction(sigs[i], &sa, NULL);
	}
	atomic_store_explicit(&done, true, memory_order_release);
}

void cairo_shutdown(void)
{
	php_request_shutdown(NULL);
	php_module_shutdown();
	sapi_shutdown();
#ifdef ZTS
	tsrm_shutdown();
#endif
}

static int close_entry(zval *entry)
{
	(void)entry;
	return ZEND_HASH_APPLY_REMOVE;
}

// Closes what the thread keeps from one PHP request to the next (a
// persistent stream, a persistent connection), last opened first, as PHP
// does when its module shuts down. Left to ts_free_thread(), a destructor
// runs after the globals it writes are freed.
static void cairo_persistent_close(void)
{
	zend_hash_reverse_apply(&EG(persistent_list), close_entry);
}

// A request thread runs one PHP request for its whole life, or in classic
// mode one for each request it takes (classic.h), which an extension may
// serve in C (cserve.h).
int cairo_thread_run(int tid, const char *runtime_file)
{
	cairo_tid = tid;
	(void)ts_resource(0);
	// PHP sets what it knows of the locale (whether it is ASCII's, whether a
	// character has one byte) for the thread that starts it. A new thread
	// has whatever was in the memory, so basename() and the case functions
	// would take one path on this thread and another on the next.
	zend_update_current_locale();
	cairo_opcache_thread();
	cairo_classic_forget();
	cairo_cserve_forget();
	int status;
	for (;;) {
		cairo_hardlimit_request(true);
		bool in_c = cairo_cserve_take(tid);
		status = cairo_startgate_startup();
		if (status != 0) {
			cairo_cserve_done();
			break;
		}
		cairo_signals_onstack();
		cairo_interrupt_register();
		if (in_c) {
			cairo_serve_in_c(cairo_cserving());
		} else {
			status = run_file(runtime_file);
		}
		cairo_interrupt_unregister();
		php_request_shutdown(NULL);
		// Freed with the request's memory; PHP before 8.6 keeps the pointer,
		// and a next request that reads no body would free it again.
		SG(request_info).content_type_dup = NULL;
		cairo_cserve_done();
		cairo_request_ended();   // after the request closed what it held
		// A request served in C may have loaded the runtime, which asks for
		// the next PHP request as every classic one does.
		if (!cairo_classic_again() && !in_c) {
			break;
		}
	}
	cairo_hardlimit_request(false);
	cairo_persistent_close();
#if PHP_VERSION_ID >= 80400
	// PHP 8.4 to 8.6 free the lists that zend_dtoa() keeps for the thread
	// (EG(strtod_state)) only when the process ends: each thread that was
	// replaced left about 300 bytes. PHP's own fix (GH-26008, in its next
	// releases) then finds them empty. Not before 8.4, where the lists are
	// the process's and the call frees the mutexes every thread takes.
	zend_shutdown_strtod();
#endif
	ts_free_thread();
	return status;
}

// PHP's threads are created here in C, not by Go: the request threads, the
// thread that boots PHP and runs server.php (cairo_boot_start()), and
// `cairo php`'s (cli.c). PHP runs each fiber on its own C stack, and Go
// accepts a call from a stack it does not know only on a thread it did not
// create: on one of its own it keeps the stack bounds it made, and a call
// from a fiber's stack fails Go's stack check and ends the process. So
// cairo_* functions and the log called inside a fiber work on each of them.
int cairo_php_thread(pthread_t *th, void *(*fn)(void *), void *arg, bool detached)
{
	pthread_attr_t attr;
	pthread_attr_init(&attr);
	pthread_attr_setstacksize(&attr, 16 * 1024 * 1024);
	if (detached) {
		pthread_attr_setdetachstate(&attr, PTHREAD_CREATE_DETACHED);
	}
	int rc = pthread_create(th, &attr, fn, arg);
	pthread_attr_destroy(&attr);
	return rc;
}

// SIGPROF (Go's CPU profiler, a process-wide timer) goes to Go's own
// threads: Go's handler aborts when it lands on a C thread while that runs
// Go code from a callback. Cairo sets max_execution_time=0 and stops PHP at
// deadlines itself, so PHP has no use for it here.
static void cairo_php_thread_signals(void)
{
	sigset_t prof;
	sigemptyset(&prof);
	sigaddset(&prof, SIGPROF);
	pthread_sigmask(SIG_BLOCK, &prof, NULL);
}

struct cairo_thread_arg {
	int tid;
	char *file;
};

static void *cairo_thread_main(void *p)
{
	struct cairo_thread_arg *arg = p;
	cairo_php_thread_signals();
	int status = cairo_thread_run(arg->tid, arg->file);
	int tid = arg->tid;
	free(arg->file);
	free(arg);
	// The thread's PHP freed its memory as it ended; the allocator gives it
	// back to the system only when asked (alloc_trim.c).
	cairo_alloc_trim(true);
	cairo_outbox_exit(tid, status);
	return NULL;
}

int cairo_thread_start(int tid, const char *runtime_file)
{
	struct cairo_thread_arg *arg = malloc(sizeof(*arg));
	if (arg == NULL) {
		return -1;
	}
	arg->tid = tid;
	arg->file = strdup(runtime_file);
	pthread_t th;
	if (cairo_php_thread(&th, cairo_thread_main, arg, true) != 0) {
		free(arg->file);
		free(arg);
		return -1;
	}
	return 0;
}

// The thread that boots PHP, runs server.php and, at the end, shuts PHP
// down: PHP wants both on the same thread. Made in C as the request
// threads are (cairo_php_thread()), it boots while cairo_boot_start()
// waits, then waits for cairo_boot_stop().
static struct {
	pthread_t th;
	pthread_mutex_t mu;
	pthread_cond_t cv;
	const char *file, *php_ini, *ini;
	bool no_ini, booted, stop;
	int status;
} cairo_booting = {.mu = PTHREAD_MUTEX_INITIALIZER, .cv = PTHREAD_COND_INITIALIZER};

static void *cairo_boot_main(void *p)
{
	(void)p;
	cairo_php_thread_signals();
	int status = cairo_boot(cairo_booting.file, cairo_booting.php_ini, cairo_booting.no_ini, cairo_booting.ini);
	pthread_mutex_lock(&cairo_booting.mu);
	cairo_booting.status = status;
	cairo_booting.booted = true;
	pthread_cond_broadcast(&cairo_booting.cv);
	while (!cairo_booting.stop) {
		pthread_cond_wait(&cairo_booting.cv, &cairo_booting.mu);
	}
	pthread_mutex_unlock(&cairo_booting.mu);
	cairo_shutdown();
	return NULL;
}

// Runs cairo_boot() on the boot thread and returns its status; -1 when the
// thread could not be made. The strings stay the caller's until
// cairo_boot_stop() has returned.
int cairo_boot_start(const char *runtime_file, const char *php_ini, bool no_ini, const char *ini)
{
	cairo_booting.file = runtime_file;
	cairo_booting.php_ini = php_ini;
	cairo_booting.no_ini = no_ini;
	cairo_booting.ini = ini;
	if (cairo_php_thread(&cairo_booting.th, cairo_boot_main, NULL, false) != 0) {
		return -1;
	}
	pthread_mutex_lock(&cairo_booting.mu);
	while (!cairo_booting.booted) {
		pthread_cond_wait(&cairo_booting.cv, &cairo_booting.mu);
	}
	int status = cairo_booting.status;
	pthread_mutex_unlock(&cairo_booting.mu);
	return status;
}

// Has the boot thread shut PHP down, and waits until it has.
void cairo_boot_stop(void)
{
	pthread_mutex_lock(&cairo_booting.mu);
	cairo_booting.stop = true;
	pthread_cond_broadcast(&cairo_booting.cv);
	pthread_mutex_unlock(&cairo_booting.mu);
	pthread_join(cairo_booting.th, NULL);
}
