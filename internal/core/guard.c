// cairo_guard(): where the unwind of a request's code ends. See guard.h.

#include <php.h>
#include <zend_exceptions.h>

#include "extension.h"
#include "fiber_data.h"
#include "guard.h"
#include "request_memory.h"
#include "own.h"

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_guard, 0, 0, 1)
	ZEND_ARG_INFO(0, fn)
	ZEND_ARG_INFO(0, must_return)
	ZEND_ARG_VARIADIC_INFO(0, args)
ZEND_END_ARG_INFO()

// exit() in code that is not the program's own: the program goes on. A fatal
// error unwinds the same way where PHP reports it at a safe point (its memory
// limit, from 8.6 on), and has ended the PHP request: no destructor runs any
// more, so the thread ends with it.
static bool ends_here(void)
{
	return !CG(unclean_shutdown) && !cairo_command_line() && !cairo_program_runs();
}

// The code that ran here passed memory_limit and was unwound: its error comes
// in the place of the unwind.
static void throw_past_memory(cairo_fiber_state *st, zval *return_value)
{
	zend_clear_exception();
	val_drop(return_value);
	ZVAL_NULL(return_value);
	zval thrown;   // PHP takes the error with its count
	ZVAL_UNDEF(&thrown);
	val_move(&thrown, &st->past_memory);
	zend_throw_exception_object(&thrown);
}

// cairo_guard(callable $fn, bool $must_return = false, mixed ...$args): mixed
// calls $fn with $args. An
// unwind that was started at the deadline ends here and becomes
// Context\DeadlineExceeded, and one of exit() ends the code that called it
// and nothing else: $fn has returned null. One of a request that passed
// memory_limit becomes the \Error of that (request_memory.c). Where that would pass for an
// answer ($must_return: a gRPC method, a handler that Go called) it is an
// Error.
PHP_FUNCTION(cairo_guard)
{
	zend_fcall_info fci;
	zend_fcall_info_cache fcc;
	bool must_return = false;
	ZEND_PARSE_PARAMETERS_START(1, -1)
		Z_PARAM_FUNC(fci, fcc)
		Z_PARAM_OPTIONAL
		Z_PARAM_BOOL(must_return)
		Z_PARAM_VARIADIC('*', fci.params, fci.param_count)
	ZEND_PARSE_PARAMETERS_END();
	cairo_fiber_data *d = EG(current_fiber_context) != NULL ? cairo_fiber_data_for(EG(current_fiber_context)) : NULL;
	cairo_fiber_state *st = d != NULL ? &d->state : NULL;
	if (st != NULL) {
		st->guards++;
		st->exited = false;
		cairo_request_memory_guarded(true);
	}
	fci.retval = return_value;
	zend_call_function(&fci, &fcc);
	if (st == NULL || --st->guards != 0) {
		return;
	}
	cairo_request_memory_guarded(false);
	bool late = st->unwound;
	// The guarded handler is over; the runtime may run the next request in
	// this same fiber, which starts unstopped.
	st->stopped = 0;
	st->unwound = false;
	if (UNEXPECTED(!Z_ISUNDEF(st->past_memory))) {
		throw_past_memory(st, return_value);
		return;
	}
	if (EG(exception) == NULL || !zend_is_unwind_exit(EG(exception)) || (!late && !ends_here())) {
		return;
	}
	zend_clear_exception();
	val_drop(return_value);
	ZVAL_NULL(return_value);
	if (late) {
		cairo_throw_deadline();
		return;
	}
	EG(exit_status) = 0;   // the thread's PHP goes on, and its end is not this exit's
	st->exited = true;
	if (must_return) {
		zend_throw_error(NULL, "exit() was called where a result has to be returned");
	}
}

bool cairo_guard_exited(void)
{
	const cairo_fiber_data *d = EG(current_fiber_context) != NULL ? cairo_fiber_data_of(EG(current_fiber_context)) : NULL;
	return d != NULL && d->state.exited;
}

static const zend_function_entry functions[] = {
	PHP_FE(cairo_guard, arginfo_cairo_guard)
	PHP_FE_END
};

zend_result cairo_guard_startup(void)
{
	return zend_register_functions(NULL, functions, NULL, MODULE_PERSISTENT);
}
