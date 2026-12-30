// The line of the code that runs, asked in the middle of an opcode.
//
// PHP's VM and its JIT keep the opcode they are at in a register and write
// it into the frame only before a step that they know to ask for it. An
// allocation past memory_limit is not one: PHP notes where it was, and reads
// the opcode of a frame that has none yet. PHP takes none (NULL, memory that
// is new) for the function's first line, but the VM's stack is made of memory
// that was used before: what stands there is then followed as a pointer, and
// the process ends. Code that calls itself without end comes there: a string
// that grows with each call is enough.
//
// So the binary looks first: an opcode that is not one of the function's is
// none. It stands in front of PHP's function, as request_memory.c does.
#include <dlfcn.h>
#include <php.h>

#include "executed_line.h"
#include "own.h"

#ifdef CAIRO_STATIC_PHP
uint32_t __real_zend_get_executed_lineno(void);
uint32_t __wrap_zend_get_executed_lineno(void);
#define CAIRO_HOOK(name) __wrap_##name
#define line_as_php() __real_zend_get_executed_lineno()
#else
#define CAIRO_HOOK(name) name
static uint32_t (*line_as_php)(void);
#endif

static bool has_opcode(const zend_execute_data *ex)
{
	const zend_op *at = ex->opline;
	const zend_op_array *code = &ex->func->op_array;
	return (at >= code->opcodes && at < code->opcodes + code->last)
		|| (at >= EG(exception_op) && at < EG(exception_op) + sizeof(EG(exception_op)) / sizeof(zend_op));
}

ZEND_API uint32_t CAIRO_HOOK(zend_get_executed_lineno)(void)
{
	zend_execute_data *ex = EG(current_execute_data);
	while (ex != NULL && (ex->func == NULL || !ZEND_USER_CODE(ex->func->type))) {
		ex = ex->prev_execute_data;
	}
	if (ex != NULL && UNEXPECTED(!has_opcode(ex))) {
		return ex->func->op_array.opcodes[0].lineno;
	}
#ifndef CAIRO_STATIC_PHP
	if (line_as_php == NULL) {   // PHP starts: nothing runs
		return 0;
	}
#endif
	return line_as_php();
}

zend_result cairo_executed_line_startup(void)
{
#ifndef CAIRO_STATIC_PHP
	line_as_php = (uint32_t (*)(void))dlsym(RTLD_NEXT, "zend_get_executed_lineno");
	if (line_as_php == NULL) {
		zend_error(E_CORE_WARNING, "cairo: PHP's zend_get_executed_lineno() was not found: %s", dlerror());
		return FAILURE;
	}
#endif
	return SUCCESS;
}
