// A fatal error of a script, on a thread that serves other requests beside
// it (isolated and fiber mode).
//
// For PHP a fatal error ends the PHP request, and under PHP-FPM that is the
// script's own. So as it reports one it settles things for the whole thread:
// every object counts as destructed (no destructor runs any more), its
// collector is off, a fiber that could not switch at that moment never can,
// and the request is ended by dropping its memory. Here other requests go on
// with their objects, so all of that is taken back once the script's code
// has been left. The script's own objects are kept from their destructors
// where its variables go (cairo_objects_silence(), from the extension that
// has them).
//
// trigger_error() with E_USER_ERROR is the one fatal error that a script asks
// for, and the one that PHP's code can go on after, because an error handler
// may return: it is reported as ever, and then the script is unwound as
// exit() unwinds it, so its variables go with it. After any other, what the
// script's stack held stays: PHP leaves it by a jump, and nobody frees those
// variables. A request thread is so replaced (the scheduler
// asks for it, cairo_local_end()), once the requests it holds have ended,
// and then PHP does end its request as one with a fatal error. A program's
// own thread has nobody to take its place and keeps that memory.

#include <php.h>
#include <zend_fibers.h>
#include <zend_exceptions.h>
#include <zend_gc.h>

#include "extension.h"
#include "mainthread.h"
#include "hardlimit.h"
#include "script_fatal.h"
#include "own.h"

typedef void (*error_cb)(int, zend_string *, const uint32_t, zend_string *);

enum { NO_SCRIPT, SCRIPT_RUNS, SCRIPT_UNWINDS };

static error_cb report;   // the process's: set at module startup

// The objects whose destructor had run, or never may, before PHP said so of
// all of them: their numbers, in order. Libc's memory, because the error can
// be that there is no other.
static __thread LIBC_LIST(uint32_t) destructed;
static __thread bool noted;     // the list is of the state before
static __thread bool silent;    // since cairo_objects_silence()
REQUEST_FLAG(left_memory);

static bool lives(const zend_object *obj)
{
	return IS_OBJ_VALID(obj);
}

static void forget(void)
{
	libc_list_drop(&destructed);
	noted = silent = false;
}

static void note(void)
{
	forget();   // of an error that ended nothing
	const zend_objects_store *store = &EG(objects_store);
	noted = true;
	for (uint32_t i = 1; i < store->top; i++) {
		const zend_object *obj = store->object_buckets[i];
		if (lives(obj) && (OBJ_FLAGS(obj) & IS_OBJ_DESTRUCTOR_CALLED) != 0 && !libc_list_push(&destructed, i)) {
			forget();   // no memory: PHP's word stands
			return;
		}
	}
}

// Every object is again what it was. One that was made since has a number
// that is not on the list, and its destructor has not run while it lives.
static void take_back(void)
{
	if (!noted) {
		return;
	}
	const zend_objects_store *store = &EG(objects_store);
	uint32_t next = 0;
	for (uint32_t i = 1; i < store->top; i++) {
		zend_object *obj = store->object_buckets[i];
		while (next < libc_list_count(&destructed) && libc_list_at(&destructed, next) < i) {
			next++;
		}
		bool was = next < libc_list_count(&destructed) && libc_list_at(&destructed, next) == i;
		if (lives(obj) && !was) {
			GC_DEL_FLAGS(obj, IS_OBJ_DESTRUCTOR_CALLED);
		}
	}
	forget();
}

void cairo_objects_silence(void)
{
	note();
	silent = noted;
	if (noted) {
		zend_objects_store_mark_destructed(&EG(objects_store));
	}
}

void cairo_objects_speak(void)
{
	take_back();
}

// Ends the script that asked for a fatal error, where one runs. No code of
// the app does from here to its end: exit()'s unwind passes every finally,
// and no destructor is called.
static bool unwinds(int type, zend_string *file, const uint32_t line, zend_string *message)
{
	cairo_fiber_data *fiber = EG(current_fiber_context) != NULL ? cairo_fiber_data_of(EG(current_fiber_context)) : NULL;
	if (fiber == NULL || fiber->script != SCRIPT_RUNS || EG(exception) != NULL || EG(current_execute_data) == NULL) {
		return false;
	}
	report(type | E_DONT_BAIL, file, line, message);
	fiber->script = SCRIPT_UNWINDS;
	cairo_objects_silence();
	if (EG(exception) == NULL) {   // an output callback can throw as the error is shown
		zend_throw_unwind_exit();
	}
	return true;
}

static void on_error(int type, zend_string *file, const uint32_t line, zend_string *message)
{
	const int ends = E_ERROR | E_CORE_ERROR | E_COMPILE_ERROR | E_USER_ERROR | E_PARSE | E_RECOVERABLE_ERROR;
	if (UNEXPECTED((type & ends) != 0) && (type & E_DONT_BAIL) == 0 && cairo_thread_id() >= 0 && !silent) {
		if ((type & E_ALL) == E_USER_ERROR && unwinds(type, file, line, message)) {
			return;
		}
		note();
	}
	report(type, file, line, message);
}

cairo_script_thread cairo_script_begins(void)
{
	cairo_fiber_data *fiber = cairo_request_is_php() || EG(current_fiber_context) == NULL ? NULL : cairo_fiber_data_for(EG(current_fiber_context));
	if (fiber != NULL) {
		fiber->script = SCRIPT_RUNS;
	}
	return (cairo_script_thread){.fiber = fiber, .blocked = zend_fiber_switch_blocked(), .collector = gc_protected()};
}

bool cairo_script_runs(void)
{
	cairo_fiber_data *fiber = EG(current_fiber_context) == NULL ? NULL : cairo_fiber_data_of(EG(current_fiber_context));
	return fiber != NULL && fiber->script == SCRIPT_RUNS;
}

// The globals of a script that a fatal error ended go home to their table.
// PHP keeps a global in the frame of the top-level code that runs (the
// script's, a file's that it includes) and has the table point there. Code
// that returns writes them back (zend_detach_symbol_table()); a fatal error
// jumps past that. The frames are on the stack of the script's fiber, which
// is freed with the fiber and used again by the next call, and the shutdown
// functions, the destructors and the script's own end read the globals after
// that: so what the table points to moves into it while the frames are
// there, and a variable that was never set leaves it.
static int global_home(zval *global)
{
	if (Z_TYPE_P(global) != IS_INDIRECT) {
		return ZEND_HASH_APPLY_KEEP;
	}
	zval *place = Z_INDIRECT_P(global);
	if (Z_TYPE_P(place) == IS_UNDEF) {
		return ZEND_HASH_APPLY_REMOVE;
	}
	val_move(global, place);
	return ZEND_HASH_APPLY_KEEP;
}

void cairo_globals_home(void)
{
	zend_hash_apply(&EG(symbol_table), global_home);
}

bool cairo_script_ended(cairo_script_thread was)
{
	bool fatal = CG(unclean_shutdown);
	bool unwound = was.fiber != NULL && was.fiber->script == SCRIPT_UNWINDS;
	if (was.fiber != NULL) {
		was.fiber->script = NO_SCRIPT;
	}
	if (unwound && !fatal) {
		cairo_objects_speak();
		return true;
	}
	if (!fatal || was.fiber == NULL) {
		forget();
		return fatal;   // classic mode: the PHP request is the script's
	}
	cairo_globals_home();   // before any call takes the place of the frames they are in
	CG(unclean_shutdown) = 0;
	cairo_hardlimit_reported();
	take_back();
	gc_protect(was.collector);
	while (!was.blocked && zend_fiber_switch_blocked()) {
		zend_fiber_switch_unblock();
	}
	left_memory = true;
	return true;
}

bool cairo_script_left_memory(void)
{
	return left_memory;
}

void cairo_script_fatal_shutdown(void)
{
	forget();   // of an error that ended more than a script
	// A program goes on to its own end, with its objects' destructors.
	if (left_memory && !cairo_program_runs()) {
		zend_objects_store_mark_destructed(&EG(objects_store));
		CG(unclean_shutdown) = 1;
	}
}

zend_result cairo_script_fatal_startup(void)
{
	report = zend_error_cb;
	zend_error_cb = on_error;
	return SUCCESS;
}
