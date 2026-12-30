// Where a fiber can be made to give way: cairo_fiber_may_give_way(), which
// extension.h declares for what decides when (the time slices).
//
// A fiber that waits has asked to: its code called something that waits, and
// whatever is on its stack below that call is prepared for other code of the
// thread to run meanwhile. One that is made to give way has not. It is asked
// from the VM's interrupt, which PHP takes at a jump, at the entry of a
// function and after a call, and there C code can be in the middle of
// something that is the thread's: usort() keeps its comparison in the
// thread's globals while its callback runs, PHP lists a class as being
// loaded and a file as included before their code has run, a property that
// __get() is asked for is marked on its object, a user error handler is
// taken off for as long as it runs. Another fiber that ran then would find
// all that as it is. So a fiber gives way only where nothing but PHP code of
// its own is under way: every function on its stack was called by PHP code,
// through the VM, up from the function the fiber began with.

#include <php.h>
#include <main/php_output.h>
#include <zend_fibers.h>
#include <zend_vm_opcodes.h>

#include "extension.h"
#include "giveway.h"
#include "mainthread.h"
#include "script_fatal.h"
#include "own.h"

// The turn of the fiber that runs, a number, and the one that
// cairo_fiber_keeps_turn() was last called in.
static __thread uint64_t turn, kept;

// How many error and exception handlers were set when the turn began.
static __thread int handlers;

// set_error_handler() and set_exception_handler() each put the handler
// before on a stack of the thread's, and the restore functions take it back.
static int handlers_set(void)
{
	return zend_stack_count(&EG(user_error_handlers)) + zend_stack_count(&EG(user_exception_handlers));
}

void cairo_giveway_turn(void)
{
	turn++;
	handlers = handlers_set();
}

void cairo_fiber_keeps_turn(void)
{
	kept = turn;
}

PHP_FUNCTION(cairo_keep_turn)
{
	ZEND_PARSE_PARAMETERS_NONE();
	cairo_fiber_keeps_turn();
}

// The internal functions that call what they are given and keep nothing of
// the thread's across the call: inside one's callback a fiber is where it
// would be had its caller made that call itself. Every other internal
// function that calls PHP back is taken for one that does keep something.
static bool only_calls(const zend_function *f)
{
#define NAMED(name) zend_string_equals_literal(f->common.function_name, name)
	return f->type == ZEND_INTERNAL_FUNCTION && f->common.scope == NULL && f->common.function_name != NULL
		&& (NAMED("cairo_guard") || NAMED("array_map") || NAMED("array_filter") || NAMED("array_reduce")
			|| NAMED("call_user_func") || NAMED("call_user_func_array") || NAMED("iterator_to_array"));
#undef NAMED
}

// Whether ex, the code of a file, runs for an include_once or a
// require_once, or for C code, which has no opcode to tell. PHP lists such a
// file as included before it runs it: another fiber that asks for it
// meanwhile is told that it is there, and finds nothing of what the rest of
// it declares.
static bool included_once(const zend_execute_data *ex)
{
	const zend_execute_data *by = ex->prev_execute_data;
	if (by == NULL || by->func == NULL || !ZEND_USER_CODE(by->func->type)
		|| by->opline == NULL || by->opline->opcode != ZEND_INCLUDE_OR_EVAL) {
		return true;
	}
	return by->opline->extended_value == ZEND_INCLUDE_ONCE || by->opline->extended_value == ZEND_REQUIRE_ONCE;
}

// Whether ex runs the file of a program (cairo_main_script()) or of a script
// (cairo_run_script()), which is the bottom of its fiber's stack: nothing
// called it, and all that is below is Cairo's own.
static bool is_whole_file(const zend_execute_data *ex)
{
	return ex->prev_execute_data == NULL && (cairo_main_runs() || cairo_script_runs());
}

// Whether the VM's stack ends with the frame of top, or of the call that top
// is preparing. PHP also takes the interrupt at the end of
// zend_call_function(), for the C code that made the call (a property
// handler after __get(), the error function after a user handler), which
// looks no different by its frames: but the frame of the function it called
// is freed after the interrupt, and is still the stack's last. A frame is as
// long as its function asks for, or longer (opcache makes a function need
// less after its callers in the file were compiled, and unpacked arguments
// are added behind): where the stack goes on behind it, a call that is
// returning is told by its frame there, which names top as its caller and was
// made by C. What is left there of an older call that reads the same is
// taken for one. A generator's own frame is not on that stack, so there it
// is the frame of what resumed it.
bool cairo_stack_settled(const zend_execute_data *top)
{
	const zend_execute_data *last = top;
	while (last != NULL) {
		if (last->func == NULL) {   // a generator that delegates (yield from)
			last = last->prev_execute_data;
		} else if (ZEND_USER_CODE(last->func->type) && last->call != NULL) {
			last = last->call;
			break;
		} else if (ZEND_USER_CODE(last->func->type) && (ZEND_CALL_INFO(last) & ZEND_CALL_GENERATOR)) {
			last = last->prev_execute_data;
		} else {
			break;
		}
	}
	if (last == NULL || last->func == NULL) {
		return false;
	}
	const zval *end = (const zval *)((const char *)last + zend_vm_calc_used_stack(ZEND_CALL_NUM_ARGS(last), last->func));
	if (end == EG(vm_stack_top)) {
		return true;
	}
	// A frame on a page of the stack that is not the last one has another
	// behind it.
	if ((const zval *)last < ZEND_VM_STACK_ELEMENTS(EG(vm_stack)) || end > EG(vm_stack_top)) {
		return false;
	}
	for (const zval *at = end; at + ZEND_CALL_FRAME_SLOT <= EG(vm_stack_top); at++) {
		const zend_execute_data *call = (const zend_execute_data *)at;
		if (call->prev_execute_data == top && (ZEND_CALL_INFO(call) & ZEND_CALL_TOP)) {
			return false;
		}
	}
	return true;
}

// Whether every function from top down to the one the fiber began with was
// called by PHP code. C code that called PHP is on the way in three shapes
// only: a generator, which PHP resumes for the code that reads it and which
// fibers switch inside as inside a function; a function of only_calls(); and
// the fiber's own beginning. An internal function at the top has returned,
// which cairo_stack_settled() told from one that still runs.
static bool called_by_php(zend_execute_data *top, const zend_execute_data *bottom)
{
	for (zend_execute_data *ex = top; ex != bottom; ex = ex->prev_execute_data) {
		if (ex == NULL) {
			return false;
		}
		if (ex->func == NULL) {
			continue;
		}
		if (!ZEND_USER_CODE(ex->func->type)) {
			if (ex != top && !only_calls(ex->func)) {
				return false;
			}
			continue;
		}
		if (ex->func->op_array.function_name == NULL) {
			if (is_whole_file(ex)) {
				return true;
			}
			if (included_once(ex)) {
				return false;
			}
		}
		if ((ZEND_CALL_INFO(ex) & ZEND_CALL_TOP) && !(ZEND_CALL_INFO(ex) & ZEND_CALL_GENERATOR)) {
			const zend_execute_data *by = ex->prev_execute_data;
			if (by != bottom && (by == NULL || by->func == NULL || !only_calls(by->func))) {
				return false;
			}
		}
	}
	return true;
}

// Whether the code at op goes on to make a call before it branches or
// returns: one is being prepared within the next few opcodes.
static bool call_follows(const zend_op *op, const zend_op *end)
{
	for (int i = 0; i < 8 && op < end; i++, op++) {
		switch (op->opcode) {
			case ZEND_JMP:
			case ZEND_JMPZ:
			case ZEND_JMPNZ:
			case ZEND_JMPZ_EX:
			case ZEND_JMPNZ_EX:
			case ZEND_FE_FETCH_R:
			case ZEND_FE_FETCH_RW:
			case ZEND_RETURN:
			case ZEND_RETURN_BY_REF:
			case ZEND_GENERATOR_RETURN:
				return false;
			case ZEND_INIT_FCALL:
			case ZEND_INIT_FCALL_BY_NAME:
			case ZEND_INIT_NS_FCALL_BY_NAME:
			case ZEND_INIT_METHOD_CALL:
			case ZEND_INIT_STATIC_METHOD_CALL:
			case ZEND_INIT_USER_CALL:
			case ZEND_INIT_DYNAMIC_CALL:
			case ZEND_NEW:
				return true;
		}
	}
	return false;
}

static bool makes_a_call(const zend_op *op)
{
	return op->opcode == ZEND_DO_ICALL || op->opcode == ZEND_DO_FCALL || op->opcode == ZEND_DO_FCALL_BY_NAME;
}

// Whether the opcode that is next follows a call of an internal function,
// with another call after it. Code that makes two calls in a row counts on
// nothing running between them (a call and the one that reads its error),
// and a slice that ended during a long call would always end right there.
// Before PHP 8.4 only: there the interrupt that PHP takes as an internal
// function returns finds the function's frame gone and the next opcode up,
// also when a jump led to it. From 8.4 the frame is still the last
// (returned_to()).
static bool after_call(const zend_execute_data *top)
{
#if PHP_VERSION_ID < 80400
	const zend_op *first = top->func->op_array.opcodes, *end = first + top->func->op_array.last;
	return top->opline > first && top->opline < end && makes_a_call(top->opline - 1) && call_follows(top->opline, end);
#else
	(void)top;
	return false;
#endif
}

#if PHP_VERSION_ID >= 80400
// The PHP code that an internal function at the top has returned to, when
// that code makes no other call before it branches or returns (the two
// calls in a row of after_call()), and NULL otherwise. From PHP 8.4 the
// interrupt is taken inside the opcode of the call, in the interpreter and
// in the code that the JIT compiled, with the function's frame still the
// last: a fiber that gives way there is where one is whose function waited,
// and PHP goes on with the rest of that opcode when it is back. Compiled
// code has few other places: a loop whose traces hand over to one another
// takes the interrupt nowhere else, and kept its thread until it was done.
// Before 8.4 an internal function is at the top only when it still runs.
static const zend_execute_data *returned_to(const zend_execute_data *top)
{
	const zend_execute_data *by = top->prev_execute_data;
	if (by == NULL || by->func == NULL || !ZEND_USER_CODE(by->func->type) || by->opline == NULL) {
		return NULL;
	}
	const zend_op *first = by->func->op_array.opcodes, *end = first + by->func->op_array.last;
	if (by->opline < first || by->opline >= end || !makes_a_call(by->opline) || call_follows(by->opline + 1, end)) {
		return NULL;
	}
	return by;
}
#endif

// Whether the opcode that is next stores an argument of the call that top
// prepares. PHP takes the opcode of a fiber that is suspended for one that
// is under way, and its collector then reads the arguments up to and
// including that opcode's (zend_unfinished_calls_gc()): this one's slot has
// not been written. The opcodes are those of interrupt_throw.c, where the
// same reading is PHP's cleanup after an exception.
static bool before_argument(const zend_execute_data *top)
{
	if (!ZEND_USER_CODE(top->func->type) || top->call == NULL || top->opline == NULL) {
		return false;
	}
	switch (top->opline->opcode) {
		case ZEND_SEND_VAL:
		case ZEND_SEND_VAL_EX:
		case ZEND_SEND_VAR:
		case ZEND_SEND_VAR_EX:
		case ZEND_SEND_FUNC_ARG:
		case ZEND_SEND_REF:
		case ZEND_SEND_VAR_NO_REF:
		case ZEND_SEND_VAR_NO_REF_EX:
		case ZEND_SEND_USER:
			return top->opline->op2_type != IS_CONST;   // a named argument is not counted before it is stored
	}
	return false;
}

// Whether a class is being loaded on the thread. PHP answers a second lookup
// of such a class with "not there" instead of calling the autoloader again.
static bool loading_class(void)
{
#if PHP_VERSION_ID >= 80600
	return zend_hash_num_elements(&EG(autoload_current_classnames)) > 0;
#else
	return EG(in_autoload) != NULL && zend_hash_num_elements(EG(in_autoload)) > 0;
#endif
}

int cairo_fiber_may_give_way(zend_string **file)
{
	zend_fiber *fiber = EG(active_fiber);
	zend_execute_data *top = EG(current_execute_data);
	*file = NULL;
	if (fiber == NULL || top == NULL || top->func == NULL || !cairo_fiber_parks() || zend_fiber_switch_blocked()
		|| (fiber->flags & ZEND_FIBER_FLAG_DESTROYED) || EG(exception) != NULL || kept == turn) {
		return CAIRO_KEEPS_ON;
	}
	// What PHP keeps for the thread while PHP code runs for it, whatever
	// called that code: a class that is being loaded, an output handler, a
	// scope that C code acts in. And a handler that the fiber set in this
	// turn and has not taken back, which is one for a few statements
	// (set_error_handler() around a call that warns): the thread's other
	// fibers would run with it, and could take it back in its place.
	if (loading_class() || OG(running) != NULL || EG(fake_scope) != NULL || handlers_set() > handlers) {
		return CAIRO_KEEPS_ON;
	}
	// C code called the PHP code that runs, or goes on after it: the fiber
	// can once it is back in code that PHP code called.
	if (!cairo_stack_settled(top) || !called_by_php(top, fiber->stack_bottom)) {
		return CAIRO_GIVES_WAY_AFTER_RETURN;
	}
	// An internal function at the top has returned: PHP called the interrupt
	// from the opcode that made the call, which it goes on with whatever the
	// interrupt did.
	if (!ZEND_USER_CODE(top->func->type)) {
#if PHP_VERSION_ID >= 80400
		const zend_execute_data *by = returned_to(top);
		if (by != NULL) {
			*file = by->func->op_array.filename;
			return CAIRO_GIVES_WAY;
		}
#endif
		return CAIRO_GIVES_WAY_AFTER_CALL;
	}
	if (after_call(top) || before_argument(top)) {
		return CAIRO_GIVES_WAY_SOON;
	}
	*file = top->func->op_array.filename;
	return CAIRO_GIVES_WAY;
}
