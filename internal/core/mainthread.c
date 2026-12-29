// The thread that runs a program (`cairo run`): mainthread.go. The program is
// one request of it, whose fibers are the program's file and its tasks.

#include <string.h>

#include <php.h>
#include <SAPI.h>

#include "cairo.h"
#include "fiber_local.h"
#include "maincode.h"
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

bool cairo_main_runs(void)
{
	return runs;
}

// cairo_main_begin(): int
// This thread is the program's from now on: the id of the request that it is.
PHP_FUNCTION(cairo_main_begin)
{
	ZEND_PARSE_PARAMETERS_NONE();
	long long id = 0;
	int tid = goMainBegin(&id);
	cairo_thread_adopt(tid);
	runs = true;
	cairo_local_program((zend_long)id);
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
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_none, 0, 0, 0)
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

ZEND_BEGIN_ARG_INFO_EX(arginfo_load, 0, 0, 3)
	ZEND_ARG_INFO(0, file)
	ZEND_ARG_INFO(0, classes)
	ZEND_ARG_INFO(0, functions)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_code_closure, 0, 0, 4)
	ZEND_ARG_INFO(0, file)
	ZEND_ARG_INFO(0, mark)
	ZEND_ARG_INFO(0, scope)
	ZEND_ARG_INFO(0, self)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_variables, 0, 0, 2)
	ZEND_ARG_INFO(0, closure)
	ZEND_ARG_INFO(0, variables)
ZEND_END_ARG_INFO()

static const zend_function_entry functions[] = {
	PHP_FE(cairo_main_begin, arginfo_none)
	PHP_FE(cairo_main_cancel, arginfo_none)
	PHP_FE(cairo_main_script, arginfo_file)
	PHP_FE(cairo_code_put, arginfo_packed)
	PHP_FE(cairo_code_get, arginfo_none)
	PHP_FE(cairo_code_of, arginfo_closure)
	PHP_FE(cairo_code_load, arginfo_load)
	PHP_FE(cairo_code_closure, arginfo_code_closure)
	PHP_FE(cairo_code_variables, arginfo_variables)
	PHP_FE(cairo_error_handler, arginfo_none)
	PHP_FE_END
};

int cairo_main_startup(void)
{
	return zend_register_functions(NULL, functions, NULL, MODULE_PERSISTENT);
}
