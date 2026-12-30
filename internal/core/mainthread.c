// The thread that runs a program (`cairo run`): mainthread.go. The program is
// one request of it, whose fibers are the program's file and its tasks.

#include <string.h>

#include <php.h>
#include <SAPI.h>

#include "cairo.h"
#include "extension.h"
#include "fiber_data.h"
#include "fiber_local.h"
#include "fiber_output.h"
#include "loop.h"
#include "maincode.h"
#include "world_repeats.h"
#include "mainthread.h"
#include "module.h"
#include "_cgo_export.h"
#include "own.h"

static int program_argc;
static char **program_argv;
static char *program_binary;

void cairo_program_set(int argc, char **argv, char *binary)
{
	program_argc = argc;
	program_argv = argv;
	program_binary = binary;
}

char *cairo_program_binary(void)
{
	return program_binary;
}

int cairo_program(char ***argv)
{
	if (argv != NULL) {
		*argv = program_argv;
	}
	return program_argc;
}

bool cairo_terminal(void)
{
	return program_argc > 0 || strcmp(sapi_module.name, "cli") == 0;
}

bool cairo_command_line(void)
{
	return program_argc == 0 && strcmp(sapi_module.name, "cli") == 0;
}

static __thread bool runs;
static __thread int64_t program;                  // the request that the program is
REQUEST_PTR(const zend_fiber_context *, file);    // the fiber of its file, until that has ended

bool cairo_main_runs(void)
{
	return runs;
}

bool cairo_program_runs(void)
{
	int64_t request;
	return runs && (cairo_running_task(&request) == 0 || request == program);
}

void cairo_main_file(bool begins)
{
	file = begins ? EG(current_fiber_context) : NULL;
	if (!begins) {
		cairo_fiber_output_to_thread();
	}
}

// cairo_main_begin(): int
// This thread is the program's from now on: the id of the request that it is.
PHP_FUNCTION(cairo_main_begin)
{
	ZEND_PARSE_PARAMETERS_NONE();
	long long id = 0;
	int tid = goMainBegin(&id);
	cairo_thread_adopt(tid);
	cairo_loop_begins();
	runs = true;
	program = id;
	cairo_local_program((zend_long)id);
	cairo_code_begin();
	RETURN_LONG((zend_long)id);
}

// cairo_main_cancel(): void
// Ends what Go does for the program and its tasks.
PHP_FUNCTION(cairo_main_cancel)
{
	ZEND_PARSE_PARAMETERS_NONE();
	if (runs) {
		goMainCancel();
	}
}

// cairo_main_beside(Fiber $fiber): bool
// Whether $fiber runs for a request that the program's thread answers, and
// not for the program.
PHP_FUNCTION(cairo_main_beside)
{
	zval *fiber;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_OBJECT(fiber)
	ZEND_PARSE_PARAMETERS_END();
	if (Z_OBJCE_P(fiber) != zend_ce_fiber) {
		zend_wrong_parameter_class_error(1, "Fiber", fiber);
		RETURN_THROWS();
	}
	const cairo_fiber_data *d = cairo_fiber_data_of(&((const zend_fiber *)Z_OBJ_P(fiber))->context);
	RETURN_BOOL(d != NULL && d->request != 0 && d->request != program);
}

// However the program ended, exit() in one of its tasks included, but for a
// fatal error, after which no fiber can run.
void cairo_main_ended(void)
{
	if (!runs || CG(unclean_shutdown)) {
		return;
	}
	zend_function *finish = zend_hash_str_find_ptr(EG(function_table), ZEND_STRL("cairo\\internal\\finish"));
	if (finish == NULL) {
		return;   // the runtime file ended before it had loaded the runtime
	}
	zend_try {
		OWN_VAL(ret);
		zend_call_known_function(finish, NULL, NULL, val_of(&ret), 0, NULL, NULL);
	} zend_end_try();
	if (file != NULL) {
		cairo_fiber_output_from(file);   // Main::$file has the fiber until PHP's request ends
	}
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_none, 0, 0, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_fiber, 0, 0, 1)
	ZEND_ARG_INFO(0, fiber)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_file, 0, 0, 1)
	ZEND_ARG_INFO(0, file)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_packed, 0, 0, 1)
	ZEND_ARG_INFO(0, packed)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_closure, 0, 0, 1)
	ZEND_ARG_INFO(0, closure)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_keep, 0, 0, 1)
	ZEND_ARG_INFO(0, keep)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_load, 0, 0, 3)
	ZEND_ARG_INFO(0, file)
	ZEND_ARG_INFO(0, classes)
	ZEND_ARG_INFO(0, functions)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_code_closure, 0, 0, 8)
	ZEND_ARG_INFO(0, file)
	ZEND_ARG_INFO(0, scope)
	ZEND_ARG_INFO(0, self)
	ZEND_ARG_INFO(0, mark)
	ZEND_ARG_INFO(0, function)
	ZEND_ARG_INFO(0, class)
	ZEND_ARG_INFO(0, nth)
	ZEND_ARG_INFO(0, count)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_variables, 0, 0, 2)
	ZEND_ARG_INFO(0, closure)
	ZEND_ARG_INFO(0, variables)
ZEND_END_ARG_INFO()

static const zend_function_entry functions[] = {
	PHP_FE(cairo_main_begin, arginfo_none)
	PHP_FE(cairo_main_cancel, arginfo_none)
	PHP_FE(cairo_main_beside, arginfo_fiber)
	PHP_FE(cairo_main_script, arginfo_file)
	PHP_FE(cairo_code_put, arginfo_packed)
	PHP_FE(cairo_code_get, arginfo_none)
	PHP_FE(cairo_code_of, arginfo_closure)
	PHP_FE(cairo_code_keep, arginfo_keep)
	PHP_FE(cairo_code_load, arginfo_load)
	PHP_FE(cairo_code_declare, arginfo_load)
	PHP_FE(cairo_code_closure, arginfo_code_closure)
	PHP_FE(cairo_code_variables, arginfo_variables)
	PHP_FE(cairo_error_handler, arginfo_none)
	PHP_FE(cairo_registered, arginfo_none)
	PHP_FE_END
};

int cairo_main_startup(void)
{
	return zend_register_functions(NULL, functions, NULL, MODULE_PERSISTENT);
}
