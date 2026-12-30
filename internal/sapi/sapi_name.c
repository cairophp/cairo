// What PHP_SAPI and php_sapi_name() say. PHP has one name for the process,
// and a program that starts a server (cairo run) is two things: its own code
// runs on a command line ("cli", what a console tool asks for), and a script
// that it serves answers a request ("cairo", as in a server). A framework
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
// it up. PHP frees no constant of ours: the table has its own back before PHP
// goes through it.

#include <string.h>
#include <php.h>
#include <SAPI.h>
#include <zend_constants.h>
#include "extension.h"
#include "sapi_name.h"
#include "own.h"

#define NAME "PHP_SAPI"

// Written as PHP starts, before it has a thread, and only read from then on.
static zend_constant programs, scripts;
static bool two_names;

static __thread zend_constant *phps;   // PHP's own, while the thread's table has one of ours in its place

static zval *place(void)
{
	return zend_hash_str_find(EG(zend_constants), NAME, sizeof(NAME) - 1);
}

static void name_it(zend_constant *c, const zend_constant *from, const char *value)
{
	*c = *from;
	int module = ZEND_CONSTANT_MODULE_NUMBER(from);
	val_set_str_shared(&c->value, zend_string_init_interned(value, strlen(value), true));
	ZEND_CONSTANT_SET_FLAGS(c, CONST_NO_FILE_CACHE, module);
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
		name_it(&programs, Z_PTR_P(c), "cli");
		name_it(&scripts, Z_PTR_P(c), "cairo");
		fn->internal_function.handler = ZEND_FN(cairo_php_sapi_name);
		fn->common.fn_flags &= ~ZEND_ACC_COMPILE_TIME_EVAL;   // opcache writes the result of a call into the code too
	}
}

static void set(zend_constant *c)
{
	zval *at = two_names ? place() : NULL;
	if (at == NULL) {
		return;
	}
	zend_constant *was = Z_PTR_P(at);
	if (was != &programs && was != &scripts) {
		phps = was;
	}
	Z_PTR_P(at) = c;
}

void cairo_sapi_name_of_script(void)
{
	set(&scripts);
}

static PHP_FUNCTION(cairo_sapi_name_of_script)
{
	ZEND_PARSE_PARAMETERS_NONE();
	set(&scripts);
}

// Called as a thread's PHP request starts, before the app's first file.
static PHP_FUNCTION(cairo_sapi_name_of_program)
{
	ZEND_PARSE_PARAMETERS_NONE();
	set(&programs);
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
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_nothing, 0, 0, IS_VOID, 0)
ZEND_END_ARG_INFO()

static const zend_function_entry functions[] = {
	PHP_FE(cairo_sapi_name_of_script, arginfo_nothing)
	PHP_FE(cairo_sapi_name_of_program, arginfo_nothing)
	PHP_FE_END
};

const cairo_extension cairo_sapi_name = {.startup = startup, .request_shutdown = request_shutdown, .functions = functions};
