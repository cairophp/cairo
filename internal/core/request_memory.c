// memory_limit for each request, where the requests of a thread run side by
// side.
//
// PHP counts the memory of a thread, and past memory_limit it ends the
// thread's whole PHP request with a fatal error. That is one request of the
// server's in isolated and classic mode. In fiber mode it is every request
// that the thread has: one heavy page took the others along, and pages that
// are all within the limit failed because they waited at the same time.
//
// So the thread keeps an account for each request, which costs a switch
// between two of them two readings of PHP's own counter: what was allocated
// and not freed since the last switch is the request's that ran. PHP looks
// at its limit when it needs memory of the system (a chunk of 2 MiB, a large
// block), and the limit is set as each request gets the thread, to what the
// thread has then and what the request may still have.
//
// A request that passes it is ended alone. PHP notes the error and has the
// VM raise it at the next safe point (zend_handle_delayed_oom()), which the
// binary defines: there the request is unwound as at its deadline, past
// every catch and finally, up to its cairo_guard(), which then throws an
// \Error in the place of PHP's fatal one. Objects that go run their
// destructors, so a pool has its connection back, and the thread goes on.
//
// What is not the request's code is not cut in the middle: Cairo's own steps
// around a handler (a form that is parsed) may have memory_limit for
// themselves, and the thread's loop too. A PHP before 8.3 raises the error
// inside the allocation, where nothing can be unwound: there all of this is
// off, and a request ends its thread's PHP request as before.
#include <dlfcn.h>
#include <php.h>
#include <zend_alloc_sizes.h>
#include <zend_builtin_functions.h>
#include <zend_exceptions.h>

#include "fiber_data.h"
#include "fiber_local.h"
#include "interrupt_flag.h"
#include "interrupt_throw.h"
#include "giveway.h"
#include "extension.h"
#include "request_memory.h"
#include "runtime_files.h"
#include "total_memory.h"
#include "own.h"

#ifdef ZEND_HAS_OOM

// What a request may have past its limit once it is being ended: for the
// error, and for the destructors of what goes.
#define ROOM (4 * 1024 * 1024)
#define LIMIT_STEP (64 * 1024)   // the heap's limit is a multiple of it, so most switches leave it as it is
#define TRACE_FRAMES 64   // of the error: code that calls itself without end has a million

REQUEST_FLAG(apart);   // each request of the thread has the limit for itself
static __thread zend_long own_limit;   // memory_limit outside the requests: each can have set its own
static __thread cairo_request_memory own;
static __thread cairo_request_memory *running;   // whose code runs, never NULL while apart
static __thread bool strict;       // it is the code that cairo_guard() can end
static __thread size_t limited;    // the heap's limit, as it was set last
static __thread int64_t since;     // what the thread had when the account was last brought up to date
static __thread int64_t held;      // what the accounts of the requests come to
static __thread uint32_t requests; // that have an account
static __thread int64_t reserved;  // what they were taken for and do not have yet
static __thread int64_t brought;   // the event that was decoded last: its request's, once that runs
static __thread int64_t swept;     // what the thread had of the system after give_back()
static __thread bool called;       // the error comes as the call of an internal function is over

// memory_limit for the code that runs, -1 for none.
static int64_t memory_limit(void)
{
	zend_long limit = running->owner == CAIRO_MEMORY_OF_THREAD ? own_limit : PG(memory_limit);
	return limit < 0 ? -1 : MAX(limit, (zend_long)ZEND_MM_CHUNK_SIZE);
}

static void bill(cairo_request_memory *m, int64_t bytes)
{
	m->used += bytes;
	if (m->owner != CAIRO_MEMORY_OF_REQUEST) {
		return;
	}
	held += bytes;
	if (m->used > m->peak) {
		reserved -= MIN(m->used, m->promised) - MIN(m->peak, m->promised);
		m->peak = m->used;
	}
}

static void begin(cairo_request_memory *m)
{
	m->begun = true;
	m->promised = cairo_total_memory_expected();
	reserved += m->promised;
	requests++;
}

static void tell(int64_t real)
{
	cairo_total_memory_tell(real + reserved, held + reserved);
}

static void settle(void)
{
	int64_t now = (int64_t)zend_memory_usage(false);
	bill(running, now - since);
	since = now;
}

// What the code that runs may add to what the thread has (since).
static int64_t may_have(int64_t limit)
{
	int64_t beside = since - held;   // the requests
	switch (running->owner) {
		case CAIRO_MEMORY_OF_PROGRAM:
			return MAX(limit - beside, 0);
		case CAIRO_MEMORY_OF_THREAD:
			return strict ? MAX(limit - beside, 0) : limit;
		case CAIRO_MEMORY_OF_REQUEST:
			break;
	}
	return MAX(limit - (running->used - (strict ? 0 : running->from)), 0) + running->room;
}

static void limit_heap(size_t limit)
{
	if (limit != limited && zend_set_memory_limit(limit) == SUCCESS) {
		limited = limit;
	}
}

// Follows settle(): the accounts are up to date.
static void set_limit(void)
{
	int64_t limit = memory_limit(), real = (int64_t)zend_memory_usage(true);
	tell(real);
	if (limit < 0) {
		limit_heap((size_t)-1);
		return;
	}
	// A program that serves nothing on its thread has what PHP gives a
	// script, chunk by chunk.
	if (running->owner == CAIRO_MEMORY_OF_PROGRAM && requests == 0 && real <= limit) {
		limit_heap((size_t)limit);
		return;
	}
	limit_heap(ZEND_MM_ALIGNED_SIZE_EX((size_t)(real + may_have(limit)), LIMIT_STEP));
}

// An error that PHP noted and did not raise yet is the request's whose code
// made it: it waits with the request.
static void switch_error(cairo_request_memory *from, cairo_request_memory *to)
{
	if (EG(delayed_oom).state == ZEND_OOM_STATE_PENDING) {
		from->error = EG(delayed_oom);
		EG(delayed_oom) = (zend_oom_info){.state = ZEND_OOM_STATE_NONE};
	}
	if (UNEXPECTED(to->error.state == ZEND_OOM_STATE_PENDING)) {
		EG(delayed_oom) = to->error;
		to->error = (zend_oom_info){.state = ZEND_OOM_STATE_NONE};
		zend_atomic_bool_store(&EG(vm_interrupt), true);
	}
}

void cairo_request_memory_enter(cairo_request_memory *m, bool guarded)
{
	if (!apart) {
		return;
	}
	if (m == NULL) {
		m = &own;
	}
	guarded = guarded && m->owner != CAIRO_MEMORY_OF_PROGRAM;
	if (m == running && guarded == strict) {
		return;
	}
	settle();
	if (m != running) {
		switch_error(running, m);
		running = m;
		if (m != &own) {
			if (m->owner == CAIRO_MEMORY_OF_REQUEST) {
				if (!m->begun) {
					begin(m);
				}
				bill(m, brought);
			}
			brought = 0;
		}
	}
	strict = guarded;
	set_limit();
}

// Chunks that earlier requests filled and left empty are memory that PHP
// hands out with no look at its limit: with many of them a request could have
// far more than memory_limit. They go back to the system before the next one
// starts, where they are a good part of what it may have. The same ones are
// not looked through twice.
static void give_back(void)
{
	int64_t limit = memory_limit(), real = (int64_t)zend_memory_usage(true);
	if (limit < 0 || real == swept || real - (int64_t)zend_memory_usage(false) < limit / 4) {
		return;
	}
	zend_mm_gc(zend_mm_get_heap());
	swept = (int64_t)zend_memory_usage(true);
}

void cairo_request_memory_guarded(bool guarded)
{
	if (!apart || running->owner != CAIRO_MEMORY_OF_REQUEST || guarded == strict) {
		return;
	}
	if (guarded) {
		give_back();
	}
	settle();
	strict = guarded;
	running->from = running->used;
	running->room = 0;
	set_limit();
}

void cairo_request_memory_end(cairo_request_memory *m)
{
	if (!apart) {
		return;
	}
	if (m == running) {
		cairo_request_memory_enter(NULL, false);
	}
	if (m->begun) {
		requests--;
		held -= m->used;
		reserved -= m->promised - MIN(m->peak, m->promised);
		cairo_total_memory_ended(m->peak);
		tell((int64_t)zend_memory_usage(true));
	}
	str_drop(&m->error.message);
	str_drop(&m->error.filename);
	*m = (cairo_request_memory){.used = 0};
}

void cairo_request_memory_begin(void)
{
	apart = true;
	own = (cairo_request_memory){.owner = CAIRO_MEMORY_OF_THREAD};
	running = &own;
	strict = false;
	held = 0;
	requests = 0;
	reserved = 0;
	brought = 0;
	since = (int64_t)zend_memory_usage(false);
	own_limit = PG(memory_limit);
	limited = 0;   // PHP set the one that the heap has
	zend_ini_entry *setting = zend_hash_str_find_ptr(EG(ini_directives), ZEND_STRL("memory_limit"));
	if (setting != NULL) {
		cairo_local_ini_own(setting);
	}
	set_limit();
}

// ini_set('memory_limit') in a request is about that request alone, and it
// fails for less than the request has, as it does for a script.
static ZEND_INI_MH((*limit_as_php));
static ZEND_INI_MH(limit_changes)
{
	if (!apart) {
		return limit_as_php(entry, new_value, mh_arg1, mh_arg2, mh_arg3, stage);
	}
	zend_long limit = new_value != NULL ? (zend_long)zend_ini_parse_uquantity_warn(new_value, entry->name) : 1 << 30;
	if (cairo_local_ini_moves()) {
		PG(memory_limit) = limit;   // the request's that runs next: its account sets the heap's
		return SUCCESS;
	}
#if PHP_VERSION_ID >= 80500
	if ((zend_ulong)limit > (zend_ulong)PG(max_memory_limit)) {
		zend_result done = limit_as_php(entry, new_value, mh_arg1, mh_arg2, mh_arg3, stage);
		own_limit = running->owner == CAIRO_MEMORY_OF_REQUEST ? own_limit : PG(memory_limit);
		limited = 0;   // PHP set another
		settle();
		set_limit();
		return done;
	}
#endif
	settle();
	int64_t has = running->owner == CAIRO_MEMORY_OF_REQUEST ? running->used : since - held;
	if (limit >= 0 && has > MAX(limit, (zend_long)ZEND_MM_CHUNK_SIZE)) {
		zend_error(E_WARNING, "Failed to set memory limit to %zd bytes (Current memory usage is %zd bytes)", (ssize_t)limit, (ssize_t)has);
		return FAILURE;
	}
	PG(memory_limit) = limit;
	own_limit = running->owner == CAIRO_MEMORY_OF_REQUEST ? own_limit : limit;
	set_limit();
	return SUCCESS;
}

bool cairo_request_memory_on(void)
{
	return apart;
}

void cairo_request_memory_forget(void)
{
	if (apart) {
		cairo_total_memory_tell(0, 0);
	}
	apart = false;
	running = NULL;
}

bool cairo_request_memory_took_event(size_t before)
{
	int64_t limit = memory_limit();
	limited = 0;   // none, for the event (wire.c)
	settle();
	int64_t size = since - (int64_t)before;
	bool fits = limit < 0 || size <= limit;
	if (running->owner == CAIRO_MEMORY_OF_PROGRAM || strict) {
		fits = limit < 0 || size <= 0 || may_have(limit) > 0;
	}
	if (running->owner == CAIRO_MEMORY_OF_THREAD && !strict) {
		brought = fits ? size : 0;
	}
	set_limit();
	return fits;
}

bool cairo_request_memory_full(void)
{
	return apart && requests > 0 && cairo_total_memory_full();
}

bool cairo_request_memory_thread_full(void)
{
	if (!apart || own_limit < 0) {
		return false;
	}
	settle();
	return since - held >= MAX(own_limit, (zend_long)ZEND_MM_CHUNK_SIZE);
}

// PHP's own message names the limit that the thread had then, which is a
// number that nobody set: this is the same one with memory_limit in it.
#define NAME_THE_LIMIT(to, message) \
	str_new(to, strpprintf, 0, "Allowed memory size of " ZEND_LONG_FMT " bytes exhausted %s", (zend_long)memory_limit(), tried(message))

static const char *tried(const zend_string *message)
{
	const char *at = strstr(ZSTR_VAL(message), "(tried");
	return at != NULL ? at : "";
}

// The error of a request, with where PHP noted it. PHP would make the trace
// of every frame of the stack, whose memory nobody has here.
static void make_error(zval *error, const zend_string *message, zend_string *file, uint32_t line)
{
	zend_execute_data *ex = EG(current_execute_data);
	EG(current_execute_data) = NULL;
	object_init_ex(error, zend_ce_error);
	EG(current_execute_data) = ex;

	OWN_STR(text);
	NAME_THE_LIMIT(&text, message);
	zend_update_property_str(zend_ce_error, Z_OBJ_P(error), ZEND_STRL("message"), str_of(&text));
	if (file != NULL) {
		zend_update_property_str(zend_ce_error, Z_OBJ_P(error), ZEND_STRL("file"), file);
		zend_update_property_long(zend_ce_error, Z_OBJ_P(error), ZEND_STRL("line"), line);
	}
	OWN_VAL(trace);
	zend_fetch_debug_backtrace(val_out(&trace), 0, DEBUG_BACKTRACE_IGNORE_ARGS, TRACE_FRAMES);
	zend_update_property(zend_ce_error, Z_OBJ_P(error), ZEND_STRL("trace"), val_of(&trace));
}

// unsafe: PHP makes a new unwind for whoever asks, with the one count that EG(exception) then has.
MAKES_OBJ(zend_create_unwind_exit);

static void unwind(void)
{
	if (EG(exception) == NULL) {
		zend_throw_unwind_exit();
	} else if (!zend_is_unwind_exit(EG(exception))) {
		OWN_OBJ(was);
		obj_move(&was, &EG(exception));
		obj_new(&EG(exception), zend_create_unwind_exit);
	}
}

// Ends the request that runs: its code is unwound up to cairo_guard(), which
// throws the error that waits there; code of it that runs outside a guard
// gets the error where it is.
static void end_request(cairo_fiber_state *st, cairo_raised raised)
{
	zend_execute_data *ex = EG(current_execute_data);
	const zend_op *next = ex->func != NULL && ZEND_USER_CODE(ex->func->type) ? ex->opline : NULL;
	// C code whose call has just returned comes as the VM does, but with that
	// call's frame.
	bool before = next != NULL && !called && raised == CAIRO_RAISED_BEFORE && cairo_stack_settled(ex);
	called = false;   // what goes now can run code of its own

	OWN_STR(message);
	OWN_STR(file);
	str_move(&message, &EG(delayed_oom).message);
	str_move(&file, &EG(delayed_oom).filename);
	running->room = ROOM;
	settle();
	set_limit();

	bool guarded = st != NULL && st->guards > 0;
	if (!guarded || Z_ISUNDEF(st->past_memory)) {
		OWN_VAL(error);
		make_error(val_out(&error), str_of(&message), str_of(&file), EG(delayed_oom).lineno);
		if (guarded) {
			val_move(&st->past_memory, &error);
		} else {
			zval thrown;   // PHP takes the error with its count
			ZVAL_UNDEF(&thrown);
			val_move(&thrown, &error);
			zend_throw_exception_object(&thrown);
		}
	}
	if (guarded) {
		unwind();
	}
	if (before) {
		cairo_unwind_before(ex, next);
	} else if (next != NULL) {
		cairo_thrown_at_interrupt();
		if (raised == CAIRO_RAISED_UNKNOWN) {
			cairo_forget_result(ex, next);
		}
	}
}

// The binary's own in the place of PHP's, for every call of it that PHP
// makes: the dynamic linker binds them so, and where PHP is linked in,
// scripts/build-static.sh has the linker rename them (--wrap).
#ifdef CAIRO_STATIC_PHP
void ZEND_FASTCALL __real_zend_handle_delayed_oom(void);
void ZEND_FASTCALL __wrap_zend_handle_delayed_oom(void);
#define CAIRO_HOOK(name) __wrap_##name
#define handle_as_php() __real_zend_handle_delayed_oom()
#else
#define CAIRO_HOOK(name) name
static void (ZEND_FASTCALL *handle_as_php)(void);
#endif

ZEND_API void ZEND_FASTCALL CAIRO_HOOK(zend_handle_delayed_oom)(void)
{
	if (!apart || EG(delayed_oom).state != ZEND_OOM_STATE_PENDING) {
		handle_as_php();
		return;
	}
	cairo_raised raised = cairo_error_taken(cairo_thread_id());
	if (running->owner == CAIRO_MEMORY_OF_REQUEST && EG(current_execute_data) != NULL) {
		cairo_fiber_state *st = cairo_owner_state();
		if ((st != NULL && st->guards > 0) || !cairo_runtime_runs()) {
			end_request(st, raised);
			return;
		}
	}
	EG(delayed_oom).state = ZEND_OOM_STATE_PENDING;   // to PHP, as it came
	OWN_STR(was);
	str_move(&was, &EG(delayed_oom).message);
	NAME_THE_LIMIT(&EG(delayed_oom).message, str_of(&was));
	str_drop(&was);
	handle_as_php();
}

#if PHP_VERSION_ID >= 80400
// PHP's own, step for step (Zend/zend_execute.c), in its place: what the VM
// does with its interrupt once an internal function has run. PHP calls a few
// of them with no frame (ZEND_FRAMELESS_ICALL_*), and the error then comes
// with that opcode as one that is next: this tells that it has run, that its
// operands are gone and that its result is there. Where PHP is linked in,
// scripts/build-static.sh makes PHP's one give way to this one.
ZEND_API ZEND_COLD void ZEND_FASTCALL zend_fcall_interrupt(zend_execute_data *call)
{
	zend_atomic_bool_store(&EG(vm_interrupt), false);
	if (zend_atomic_bool_load(&EG(timed_out))) {
		zend_timeout();
	} else if (ZEND_HAS_OOM()) {
		called = true;
		CAIRO_HOOK(zend_handle_delayed_oom)();
		called = false;
	} else if (zend_interrupt_function) {
		zend_interrupt_function(call);
	}
}
#endif

zend_result cairo_request_memory_startup(void)
{
#ifndef CAIRO_STATIC_PHP
	handle_as_php = (void (ZEND_FASTCALL *)(void))dlsym(RTLD_NEXT, "zend_handle_delayed_oom");
	if (handle_as_php == NULL) {
		zend_error(E_CORE_WARNING, "cairo: PHP's own handler of memory_limit was not found: %s", dlerror());
		return FAILURE;
	}
#endif
	zend_ini_entry *setting = zend_hash_str_find_ptr(EG(ini_directives), ZEND_STRL("memory_limit"));
	if (setting != NULL && setting->on_modify != NULL) {
		limit_as_php = setting->on_modify;
		setting->on_modify = limit_changes;
	}
	return SUCCESS;
}

#else

void cairo_request_memory_begin(void)
{
}

bool cairo_request_memory_full(void)
{
	return false;
}

bool cairo_request_memory_on(void)
{
	return false;
}

void cairo_request_memory_enter(cairo_request_memory *m, bool guarded)
{
}

void cairo_request_memory_guarded(bool guarded)
{
}

void cairo_request_memory_end(cairo_request_memory *m)
{
}

void cairo_request_memory_forget(void)
{
}

bool cairo_request_memory_took_event(size_t before)
{
	return true;
}

bool cairo_request_memory_thread_full(void)
{
	return false;
}

zend_result cairo_request_memory_startup(void)
{
	return SUCCESS;
}

#endif
