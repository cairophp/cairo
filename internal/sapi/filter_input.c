// filter_input() for the requests whose input PHP did not read itself. See
// filter_input.h.

#include <php.h>
#include <SAPI.h>
#include <main/php_variables.h>
#include <zend_modules.h>
#include <zend_smart_str.h>

#include "filter_input.h"

enum { KINDS = 4 };
static const int parse_arg[KINDS] = {PARSE_GET, PARSE_POST, PARSE_COOKIE, PARSE_SERVER};
static const int track_vars[KINDS] = {TRACK_VARS_GET, TRACK_VARS_POST, TRACK_VARS_COOKIE, TRACK_VARS_SERVER};

// Set at module startup, before any PHP thread exists.
static zend_module_entry *filter;   // PHP's filter extension, where PHP has it
static zif_handler originals[3];

static __thread zval kept[KINDS];   // the request's arrays, in the order above
static __thread bool fed;           // the filter extension has this request's input

// Hands the values of an array to PHP's input filter under the names a
// query string has for them ("a[b][c]"), which is how it took them when PHP
// read the input. A value that is no text (what an app put in $_SERVER as
// its thread started) is no input.
static void hand_over(int arg, zval *array, smart_str *name)
{
	size_t len = name->s != NULL ? ZSTR_LEN(name->s) : 0;
	zend_ulong index;
	zend_string *key;
	zval *value;
	ZEND_HASH_FOREACH_KEY_VAL(Z_ARRVAL_P(array), index, key, value) {
		ZVAL_DEREF(value);
		bool unnamed = key != NULL && ZSTR_LEN(key) == 0 && len == 0;
		if (unnamed || (Z_TYPE_P(value) > IS_STRING && Z_TYPE_P(value) != IS_ARRAY)) {
			continue;
		}
		if (len > 0) {
			smart_str_appendc(name, '[');
		}
		if (key != NULL) {
			smart_str_append(name, key);
		} else {
			smart_str_append_long(name, (zend_long)index);
		}
		if (len > 0) {
			smart_str_appendc(name, ']');
		}
		if (Z_TYPE_P(value) == IS_ARRAY) {
			hand_over(arg, value, name);
		} else {
			smart_str_0(name);
			zend_string *text = zval_get_string(value);
			// The filter may put another value in the place of this one.
			char *val = estrndup(ZSTR_VAL(text), ZSTR_LEN(text));
			size_t new_len;
			sapi_module.input_filter(arg, ZSTR_VAL(name->s), &val, ZSTR_LEN(text), &new_len);
			efree(val);
			zend_string_release(text);
		}
		ZSTR_LEN(name->s) = len;
	} ZEND_HASH_FOREACH_END();
}

// One kind of input, from the array the request named or, with none, from
// PHP's own. The input filter also writes each value into the array PHP has
// for that kind of the PHP request, so an empty one stands in for it.
static void feed(int kind, zval *from)
{
	zval *own = &PG(http_globals)[track_vars[kind]], held;
	ZVAL_COPY_VALUE(&held, own);
	if (from == NULL) {
		from = &held;
	}
	if (Z_TYPE_P(from) == IS_ARRAY) {
		array_init(own);
		smart_str name = {0};
		hand_over(parse_arg[kind], from, &name);
		smart_str_free(&name);
		zval_ptr_dtor(own);
	}
	ZVAL_COPY_VALUE(own, &held);
}

static void feed_once(void)
{
	if (fed) {
		return;
	}
	fed = true;
	if (Z_TYPE(kept[0]) == IS_ARRAY) {
		for (int i = 0; i < KINDS; i++) {
			feed(i, &kept[i]);
		}
	} else if (cairo_request_is_php()) {
		feed(KINDS - 1, NULL);   // PHP read the rest itself, with the filter
	}
}

#define FEEDS(name, i) \
	static ZEND_NAMED_FUNCTION(name) \
	{ \
		feed_once(); \
		originals[i](INTERNAL_FUNCTION_PARAM_PASSTHRU); \
	}

FEEDS(filter_input_fed, 0)
FEEDS(filter_input_array_fed, 1)
FEEDS(filter_has_var_fed, 2)

void cairo_filter_input_end(void)
{
	for (int i = 0; i < KINDS; i++) {
		zval_ptr_dtor(&kept[i]);
		ZVAL_UNDEF(&kept[i]);
	}
	if (fed && filter != NULL && filter->request_shutdown_func != NULL) {
		filter->request_shutdown_func(filter->type, filter->module_number);
	}
	fed = false;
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
	if (filter == NULL) {
		return;
	}
	cairo_filter_input_end();
	for (int i = 0; i < KINDS; i++) {
		ZVAL_COPY(&kept[i], in[i]);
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
		{"filter_input", filter_input_fed},
		{"filter_input_array", filter_input_array_fed},
		{"filter_has_var", filter_has_var_fed},
	};
	filter = zend_hash_str_find_ptr(&module_registry, ZEND_STRL("filter"));
	for (int i = 0; filter != NULL && i < 3; i++) {
		zend_function *fn = zend_hash_str_find_ptr(CG(function_table), wrapped[i].name, strlen(wrapped[i].name));
		if (fn == NULL || fn->type != ZEND_INTERNAL_FUNCTION) {
			filter = NULL;   // not the filter extension PHP comes with
			return;
		}
		originals[i] = fn->internal_function.handler;
		fn->internal_function.handler = wrapped[i].with;
	}
}

// The PHP request's memory is gone, and what pointed into it with it.
static void filter_input_request_end(void)
{
	for (int i = 0; i < KINDS; i++) {
		ZVAL_UNDEF(&kept[i]);
	}
	fed = false;
}

const cairo_extension cairo_filter_input = {
	.startup = filter_input_startup,
	.request_shutdown = cairo_filter_input_end,
	.request_end = filter_input_request_end,
	.functions = filter_input_functions,
};
