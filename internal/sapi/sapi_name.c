// What PHP_SAPI and php_sapi_name() say. PHP has one name for the process,
// and a program that starts a server (cairo run) is two things: its own code
// and its tasks run on a command line ("cli", what a console tool asks for),
// and what it serves, a handler or a script, answers a request ("cairo", as
// in a server). A framework
// asks to know which: with "cli" Laravel takes a page for a console command
// and Symfony writes its error page for a terminal.
//
// PHP and opcache write the value of PHP_SAPI into the code they compile, and
// opcache shares that code between the two: a file that the program loaded
// first would say "cli" in every script. They do that with a constant of the
// process (CONST_PERSISTENT), and PHP without opcache with every constant it
// knows by then unless it is told not to, as opcache tells it. So on a
// program's threads the constant is one of the thread's from before the app's
// first file is compiled until the PHP request ends, and compiled code looks
// it up. Once: it keeps the address of the constant that it found, so a
// thread has one of its own and what changes is the value in it. PHP frees no
// constant of ours: the table has its own back before PHP goes through it.
//
// A thread that answers a program's requests says "cairo" for its life. With
// one thread (--threads 1) the requests are fibers beside the program on its
// own thread, and there "cli" is what the program's request keeps
// (cairo_request_keeps): whichever request runs, the name is its own.

#include <string.h>
#include <php.h>
#include <SAPI.h>
#include <zend_constants.h>
#include "extension.h"
#include "sapi_name.h"
#include "own.h"

#define NAME "PHP_SAPI"

// Written as PHP starts, before it has a thread, and only read from then on.
static zend_string *programs, *scripts;   // interned: no count of theirs
static bool two_names;

static __thread zend_constant own;     // what the thread's table has in the place of PHP's

static __thread zend_constant *phps;   // PHP's own, while the thread's table has one of ours in its place

static __thread bool beside;           // requests run beside the program on its thread

static zval *place(void)
{
	return zend_hash_str_find(EG(zend_constants), NAME, sizeof(NAME) - 1);
}


static PHP_FUNCTION(cairo_php_sapi_name)
{
	ZEND_PARSE_PARAMETERS_NONE();
	const zend_constant *c = zend_hash_str_find_ptr(EG(zend_constants), NAME, sizeof(NAME) - 1);
	RETURN_STRING(c != NULL ? Z_STRVAL(c->value) : sapi_module.name);
}

static void startup(void)
{
	const zval *c = place();
	zend_function *fn = zend_hash_str_find_ptr(CG(function_table), ZEND_STRL("php_sapi_name"));
	two_names = cairo_terminal() && !cairo_command_line() && c != NULL && fn != NULL;
	if (two_names) {
		programs = zend_string_init_interned(ZEND_STRL("cli"), true);
		scripts = zend_string_init_interned(ZEND_STRL("cairo"), true);
		fn->internal_function.handler = ZEND_FN(cairo_php_sapi_name);
		fn->common.fn_flags &= ~ZEND_ACC_COMPILE_TIME_EVAL;   // opcache writes the result of a call into the code too
	}
}

static void set(zend_string *name)
{
	if (!two_names) {
		return;
	}
	if (phps == NULL) {
		zval *at = place();
		if (at == NULL) {
			return;
		}
		phps = Z_PTR_P(at);
		own = *phps;
		ZEND_CONSTANT_SET_FLAGS(&own, CONST_NO_FILE_CACHE, ZEND_CONSTANT_MODULE_NUMBER(phps));
		Z_PTR_P(at) = &own;
	}
	val_set_str_shared(&own.value, name);
}

void cairo_sapi_name_of_script(void)
{
	set(scripts);
}

static PHP_FUNCTION(cairo_sapi_name_of_script)
{
	ZEND_PARSE_PARAMETERS_NONE();
	set(scripts);
}

// Called as a thread's PHP request starts, before the app's first file.
// served: the thread is one that answers the program's requests.
static PHP_FUNCTION(cairo_sapi_name_of_program)
{
	bool served;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_BOOL(served)
	ZEND_PARSE_PARAMETERS_END();
	set(served ? scripts : programs);
	if (two_names) {
		CG(compiler_options) |= ZEND_COMPILE_NO_CONSTANT_SUBSTITUTION;
	}
}

static void request_shutdown(void)
{
	if (phps != NULL) {
		zval *at = place();
		if (at != NULL) {
			Z_PTR_P(at) = phps;
		}
		phps = NULL;
	}
	beside = false;
}

// The program's servers start on its own thread, whose requests run beside it
// from now on: "cli" is the program's alone.
static PHP_FUNCTION(cairo_sapi_name_beside)
{
	ZEND_PARSE_PARAMETERS_NONE();
	beside = two_names;
}

static bool named_script(void)
{
	return !beside || Z_STR(own.value) != programs;
}

static void *take_program(void)
{
	set(scripts);
	return programs;
}

static void give_program(void *state)
{
	set(state);
}

static void drop_program(void *state)
{
}

static const cairo_request_keeps keeps = {
	.empty = named_script, .take = take_program, .give = give_program, .drop = drop_program,
};

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_nothing, 0, 0, IS_VOID, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_of_program, 0, 1, IS_VOID, 0)
	ZEND_ARG_TYPE_INFO(0, served, _IS_BOOL, 0)
ZEND_END_ARG_INFO()

static const zend_function_entry functions[] = {
	PHP_FE(cairo_sapi_name_of_script, arginfo_nothing)
	PHP_FE(cairo_sapi_name_of_program, arginfo_of_program)
	PHP_FE(cairo_sapi_name_beside, arginfo_nothing)
	PHP_FE_END
};

const cairo_extension cairo_sapi_name = {.startup = startup, .request_shutdown = request_shutdown, .functions = functions, .request_keeps = &keeps};
