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

// Where nobody knows whether the opcode has begun: what it was to write may
// be there or be a value of another function's, and is not freed.
void cairo_forget_result(zend_execute_data *ex, const zend_op *op)
{
	if ((op->result_type & (IS_TMP_VAR | IS_VAR)) != 0 && op->opcode != ZEND_ADD_ARRAY_ELEMENT && op->opcode != ZEND_ADD_ARRAY_UNPACK
		&& op->opcode != ZEND_ROPE_INIT && op->opcode != ZEND_ROPE_ADD) {
		ZVAL_UNDEF(ZEND_CALL_VAR(ex, op->result.var));
	}
}

// What the opcode that was next would have taken: PHP's own cleanup leaves it
// to the opcode, which it takes for one that has begun.
static void drop_operand(zend_execute_data *ex, const zend_op *next, const zend_live_range *range)
{
	uint32_t at = range->var & ~ZEND_LIVE_MASK;
	zval *var = ZEND_CALL_VAR(ex, at);
	switch (range->var & ZEND_LIVE_MASK) {
		case ZEND_LIVE_LOOP:
			if (Z_TYPE_P(var) != IS_ARRAY && Z_FE_ITER_P(var) != (uint32_t)-1) {
				zend_hash_iterator_del(Z_FE_ITER_P(var));
			}
			ZEND_FALLTHROUGH;
		case ZEND_LIVE_TMPVAR:
			val_drop(var);
			break;
		case ZEND_LIVE_ROPE: {
			// The last part is added by the opcode itself: those before it.
			zend_string **parts = (zend_string **)var;
			for (uint32_t i = 0; i < next->extended_value; i++) {
				str_drop(&parts[i]);
			}
			break;
		}
		case ZEND_LIVE_SILENCE:
			if (E_HAS_ONLY_FATAL_ERRORS(EG(error_reporting)) && !E_HAS_ONLY_FATAL_ERRORS(Z_LVAL_P(var))) {
				EG(error_reporting) = Z_LVAL_P(var);
			}
			break;
	}
}

#if PHP_VERSION_ID < 80400
static bool takes(const zend_op *op, uint32_t var)
{
	const zend_op *data = op[1].opcode == ZEND_OP_DATA ? op + 1 : NULL;
	return ((op->op1_type & (IS_TMP_VAR | IS_VAR)) && op->op1.var == var)
		|| ((op->op2_type & (IS_TMP_VAR | IS_VAR)) && op->op2.var == var)
		|| (data != NULL && (data->op1_type & (IS_TMP_VAR | IS_VAR)) && data->op1.var == var);
}

// Before PHP 8.4 the VM takes its interrupt between the call of an internal
// function and the opcode behind it. A result that this one takes has no live
// range, because PHP has nothing happen between two opcodes that follow.
static void drop_result(zend_execute_data *ex, const zend_op_array *code, uint32_t at)
{
	if (at == 0) {
		return;
	}
	const zend_op *call = &code->opcodes[at - 1];
	if ((call->opcode != ZEND_DO_ICALL && call->opcode != ZEND_DO_FCALL && call->opcode != ZEND_DO_FCALL_BY_NAME)
		|| (call->result_type & (IS_TMP_VAR | IS_VAR)) == 0 || !takes(call + 1, call->result.var)) {
		return;
	}
	for (int i = 0; i < code->last_live_range; i++) {
		if (code->live_range[i].end == at && (code->live_range[i].var & ~ZEND_LIVE_MASK) == call->result.var) {
			return;
		}
	}
	val_drop(ZEND_CALL_VAR(ex, call->result.var));
}
#endif

void cairo_unwind_before(zend_execute_data *ex, const zend_op *next)
{
	const zend_op_array *code = &ex->func->op_array;
	if (next >= code->opcodes && next < code->opcodes + code->last) {
		uint32_t at = (uint32_t)(next - code->opcodes);
		zend_cleanup_unfinished_execution(ex, at, 0);
		for (int i = 0; i < code->last_live_range; i++) {
			if (code->live_range[i].end == at) {
				drop_operand(ex, next, &code->live_range[i]);
			}
		}
#if PHP_VERSION_ID < 80400
		drop_result(ex, code, at);
#endif
	}
	EG(opline_before_exception) = NULL;   // to PHP: before the opcode, with nothing of the frame left
}
