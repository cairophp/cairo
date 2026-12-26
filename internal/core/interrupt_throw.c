// An exception thrown at the VM's interrupt (the deadline's
// DeadlineExceeded, the unwind after it, a signal handler's) comes BEFORE
// the opcode that was next: the interrupt is taken at a jump's target and at
// a function's first opcode, and that opcode has not run. PHP then cleans up
// as it does after an opcode that threw while it ran, and for two kinds of
// opcode that means freeing what the opcode itself was to store:
//
//   - ZEND_ROPE_INIT and ZEND_ROPE_ADD store the next part of an
//     interpolated string ("a $b c"), and the cleanup releases the parts up
//     to and including that one (cleanup_live_vars(), ZEND_LIVE_ROPE);
//   - the ZEND_SEND_* opcodes store the next argument of a call that is
//     being prepared, and the cleanup destroys the arguments up to and
//     including that one (cleanup_unfinished_calls()).
//
// The slot holds whatever was there last, often the pointer of a string that
// is freed by now or is somebody else's: released once more, it corrupts
// the heap. So before PHP cleans up, the slot gets a value that is safe to
// free. Every other opcode is safe as PHP has it: zend_interrupt_helper
// clears the result of the opcode that has not run, and what that opcode was
// to consume is not freed twice.

#include <php.h>
#include <zend_vm_opcodes.h>

#include "interrupt_throw.h"
#include "own.h"

void cairo_thrown_at_interrupt(void)
{
	zend_execute_data *ex = EG(current_execute_data);
	const zend_op *op = EG(opline_before_exception);
	// After an internal function the interrupt is taken inside the opcode of
	// its call, which has run: the frame is the function's then, not PHP code.
	if (ex == NULL || ex->func == NULL || !ZEND_USER_CODE(ex->func->type) || op == NULL
		|| op < ex->func->op_array.opcodes || op >= ex->func->op_array.opcodes + ex->func->op_array.last) {
		return;
	}
	switch (op->opcode) {
		case ZEND_ROPE_INIT:
			*(zend_string **)ZEND_CALL_VAR(ex, op->result.var) = ZSTR_EMPTY_ALLOC();
			break;
		case ZEND_ROPE_ADD:
			((zend_string **)ZEND_CALL_VAR(ex, op->op1.var))[op->extended_value] = ZSTR_EMPTY_ALLOC();
			break;
		case ZEND_SEND_VAL:
		case ZEND_SEND_VAL_EX:
		case ZEND_SEND_VAR:
		case ZEND_SEND_VAR_EX:
		case ZEND_SEND_FUNC_ARG:
		case ZEND_SEND_REF:
		case ZEND_SEND_VAR_NO_REF:
		case ZEND_SEND_VAR_NO_REF_EX:
		case ZEND_SEND_USER:
			// A named argument (a constant second operand) is not counted
			// before its opcode has run.
			if (op->op2_type != IS_CONST && ex->call != NULL) {
				ZVAL_UNDEF(ZEND_CALL_VAR(ex->call, op->result.var));
			}
			break;
	}
}
