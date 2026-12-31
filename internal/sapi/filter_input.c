// filter_input() for the requests whose input PHP did not read itself. See
// filter_input.h.

#include <php.h>
#include <SAPI.h>
#include <main/php_variables.h>
#include <zend_modules.h>

#include "filter_input.h"
#include "hooks.h"
#include "fiber_request.h"
#include "own.h"

enum { KINDS = CAIRO_INPUT_KINDS, SERVER = KINDS - 1 };
static const int parse_arg[KINDS] = {PARSE_GET, PARSE_POST, PARSE_COOKIE, PARSE_SERVER};

// FILTER_DEFAULT (FILTER_UNSAFE_RAW), which PHP has in a header of its own.
enum { DEFAULT_FILTER = 516 };

// Set at module startup, before any PHP thread exists.
static zif_handler originals[3];
static zend_function *filter_var, *filter_var_array;

REQUEST_VALS(kept, KINDS);   // the request's arrays, in the order above

static bool is_text(const zval *value)
{
	return Z_TYPE_P(value) <= IS_STRING || Z_TYPE_P(value) == IS_ARRAY;
}

// The array that a call reads: the request's, where Cairo's PHP built its
// superglobals, and $_SERVER alone where PHP read the rest itself. NULL:
// what PHP's own function finds, which for any request of Cairo's is
// nothing.
static zval *input_of(zend_long type)
{
	int kind = 0;
	while (kind < KINDS && parse_arg[kind] != type) {
		kind++;
	}
	if (kind == KINDS) {
		return NULL;
	}
	cairo_request_superglobals();
	zval *from = &kept[kind];
	if (kind == SERVER && Z_TYPE_P(from) != IS_ARRAY && cairo_request_is_php()) {
		zend_is_auto_global(ZSTR_KNOWN(ZEND_STR_AUTOGLOBAL_SERVER));   // PHP fills it at its first use
		from = &PG(http_globals)[TRACK_VARS_SERVER];
	}
	return Z_TYPE_P(from) == IS_ARRAY && zend_hash_num_elements(Z_ARRVAL_P(from)) > 0 ? from : NULL;
}

// One value of it. A value that is no text (what an app put in $_SERVER as
// its thread started) is no input.
static zval *value_of(zend_long type, zend_string *name)
{
	zval *from = input_of(type);
	zval *value = from == NULL ? NULL : zend_hash_find_deref(Z_ARRVAL_P(from), name);
	return value != NULL && is_text(value) ? value : NULL;
}

// An argument that PHP takes as an array or an integer, for another call.
static void set_options(zval *place, const HashTable *array, zend_long number, zval *given)
{
	if (array != NULL) {
		val_share(place, given);
	} else {
		ZVAL_LONG(place, number);
	}
}

// filter_input() of a value that is there is filter_var() of it, and
// filter_input_array() is filter_var_array(): the same code of PHP's with
// the same filters and options. What is not there is PHP's own function's
// to answer, which looks for a default and reads the flags.
static ZEND_NAMED_FUNCTION(filter_input_here)
{
	zend_long type, filter = DEFAULT_FILTER, number = 0;
	zend_string *name;
	HashTable *options = NULL;
	ZEND_PARSE_PARAMETERS_START(2, 4)
		Z_PARAM_LONG(type)
		Z_PARAM_STR(name)
		Z_PARAM_OPTIONAL
		Z_PARAM_LONG(filter)
		Z_PARAM_ARRAY_HT_OR_LONG(options, number)
	ZEND_PARSE_PARAMETERS_END();
	zval *value = value_of(type, name);
	if (value == NULL) {
		cairo_read_as(execute_data, 1, type);
		cairo_read_as(execute_data, 3, filter);
		originals[0](INTERNAL_FUNCTION_PARAM_PASSTHRU);
		return;
	}
	OWN_ARGS(args, 3);
	val_share(arg(args, 0), value);
	ZVAL_LONG(arg(args, 1), filter);
	set_options(arg(args, 2), options, number, ZEND_CALL_ARG(execute_data, 4));
	own_call_known(filter_var, NULL, args, return_value);
}

static ZEND_NAMED_FUNCTION(filter_input_array_here)
{
	zend_long type, number = DEFAULT_FILTER;
	HashTable *options = NULL;
	bool add_empty = true;
	ZEND_PARSE_PARAMETERS_START(1, 3)
		Z_PARAM_LONG(type)
		Z_PARAM_OPTIONAL
		Z_PARAM_ARRAY_HT_OR_LONG(options, number)
		Z_PARAM_BOOL(add_empty)
	ZEND_PARSE_PARAMETERS_END();
	zval *from = input_of(type);
	if (from == NULL) {
		cairo_read_as(execute_data, 1, type);
		originals[1](INTERNAL_FUNCTION_PARAM_PASSTHRU);
		return;
	}
	OWN_ARGS(args, 3);
	val_share(arg(args, 0), from);
	set_options(arg(args, 1), options, number, ZEND_CALL_ARG(execute_data, 2));
	ZVAL_BOOL(arg(args, 2), add_empty);
	own_call_known(filter_var_array, NULL, args, return_value);
}

static ZEND_NAMED_FUNCTION(filter_has_var_here)
{
	zend_long type;
	zend_string *name;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_LONG(type)
		Z_PARAM_STR(name)
	ZEND_PARSE_PARAMETERS_END();
	if (value_of(type, name) != NULL) {
		RETURN_TRUE;
	}
	cairo_read_as(execute_data, 1, type);
	originals[2](INTERNAL_FUNCTION_PARAM_PASSTHRU);
}

void cairo_filter_input_end(void)
{
	for (int i = 0; i < KINDS; i++) {
		val_drop(&kept[i]);
	}
}

void cairo_filter_input_exchange(zval arrays[CAIRO_INPUT_KINDS])
{
	for (int i = 0; i < KINDS; i++) {
		val_swap(&kept[i], &arrays[i]);
	}
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_cairo_input_for_filter, 0, 4, IS_VOID, 0)
	ZEND_ARG_TYPE_INFO(0, get, IS_ARRAY, 0)
	ZEND_ARG_TYPE_INFO(0, post, IS_ARRAY, 0)
	ZEND_ARG_TYPE_INFO(0, cookie, IS_ARRAY, 0)
	ZEND_ARG_TYPE_INFO(0, server, IS_ARRAY, 0)
ZEND_END_ARG_INFO()

// cairo_input_for_filter(array $get, array $post, array $cookie, array $server): void
// The input of the request that begins, for filter_input() to find.
static PHP_FUNCTION(cairo_input_for_filter)
{
	zval *in[KINDS];
	ZEND_PARSE_PARAMETERS_START(KINDS, KINDS)
		Z_PARAM_ARRAY(in[0])
		Z_PARAM_ARRAY(in[1])
		Z_PARAM_ARRAY(in[2])
		Z_PARAM_ARRAY(in[3])
	ZEND_PARSE_PARAMETERS_END();
	for (int i = 0; i < KINDS; i++) {
		val_share(&kept[i], in[i]);
	}
}

static const zend_function_entry filter_input_functions[] = {
	PHP_FE(cairo_input_for_filter, arginfo_cairo_input_for_filter)
	PHP_FE_END
};

// Before any PHP thread copies the function table.
static void filter_input_startup(void)
{
	static const struct {
		const char *name;
		zif_handler with;
	} wrapped[3] = {
		{"filter_input", filter_input_here},
		{"filter_input_array", filter_input_array_here},
		{"filter_has_var", filter_has_var_here},
	};
	HashTable *functions = CG(function_table);
	filter_var = zend_hash_str_find_ptr(functions, ZEND_STRL("filter_var"));
	filter_var_array = zend_hash_str_find_ptr(functions, ZEND_STRL("filter_var_array"));
	if (filter_var == NULL || filter_var_array == NULL) {
		return;   // a PHP with no filter extension
	}
	for (int i = 0; i < 3; i++) {
		zend_function *fn = zend_hash_str_find_ptr(functions, wrapped[i].name, strlen(wrapped[i].name));
		if (fn != NULL && fn->type == ZEND_INTERNAL_FUNCTION) {
			originals[i] = fn->internal_function.handler;
			fn->internal_function.handler = wrapped[i].with;
		}
	}
}

const cairo_extension cairo_filter_input = {
	.startup = filter_input_startup,
	.request_shutdown = cairo_filter_input_end,
	.functions = filter_input_functions,
};
