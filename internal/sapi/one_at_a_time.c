// Functions of PHP's that call the app's code while they work in memory which
// PHP has once for the thread, and which neither the engine nor an extension
// can move with a fiber: PHP keeps it to one file.
//
// array_multisort() sets how it compares for the thread, frees that as it
// ends, and compares objects by their __toString(). Two of them at a time
// ended in memory that was freed: the server crashed. preg_replace_callback()
// has one block for the matches of the thread, and a note that it is in use,
// which a pattern of 32 groups or more takes back although another call works
// in it: the next call then wrote its matches into that one's.
//
// So the app's code that such a call runs does not let another fiber on: a
// socket or a sleep of PHP's own waits with the thread there, and a wait of
// Cairo's throws the FiberError that it throws in a destructor which PHP's
// collector runs.

#include <php.h>
#include <zend_fibers.h>

#include "extension.h"
#include "own.h"

enum { MULTISORT, REPLACE, REPLACE_ARRAY, FUNCTIONS };
static zif_handler originals[FUNCTIONS];

#define GROUPS 32   // PHP_PCRE_PREALLOC_MDATA_SIZE, the whole match counted

static void alone(int which, INTERNAL_FUNCTION_PARAMETERS)
{
	if (EG(active_fiber) == NULL) {
		originals[which](INTERNAL_FUNCTION_PARAM_PASSTHRU);
		return;
	}
	zend_fiber_switch_block();
	zend_try {
		originals[which](INTERNAL_FUNCTION_PARAM_PASSTHRU);
	} zend_catch {
		zend_fiber_switch_unblock();
		zend_bailout();
	} zend_end_try();
	zend_fiber_switch_unblock();
}

// Whether a pattern can have as many groups: each begins with a bracket.
static bool many_groups(const zend_string *pattern)
{
	int groups = 1;
	const char *at = ZSTR_VAL(pattern), *end = at + ZSTR_LEN(pattern);
	while ((at = memchr(at, '(', (size_t)(end - at))) != NULL) {
		if (++groups > GROUPS) {
			return true;
		}
		at++;
	}
	return false;
}

static bool any_many(const zval *patterns, bool keys)
{
	if (Z_TYPE_P(patterns) == IS_STRING) {
		return !keys && many_groups(Z_STR_P(patterns));
	}
	if (Z_TYPE_P(patterns) != IS_ARRAY) {
		return false;
	}
	zend_string *key;
	zval *value;
	EACH_STR_KEY_VAL(Z_ARRVAL_P(patterns), key, value) {
		ZVAL_DEREF(value);
		if (keys ? key != NULL && many_groups(key) : Z_TYPE_P(value) == IS_STRING && many_groups(Z_STR_P(value))) {
			return true;
		}
	}
	return false;
}

static void replaces(int which, INTERNAL_FUNCTION_PARAMETERS)
{
	if (ZEND_NUM_ARGS() > 0 && any_many(ZEND_CALL_ARG(execute_data, 1), which == REPLACE_ARRAY)) {
		alone(which, INTERNAL_FUNCTION_PARAM_PASSTHRU);
	} else {
		originals[which](INTERNAL_FUNCTION_PARAM_PASSTHRU);
	}
}

static ZEND_NAMED_FUNCTION(multisort) { alone(MULTISORT, INTERNAL_FUNCTION_PARAM_PASSTHRU); }
static ZEND_NAMED_FUNCTION(replace) { replaces(REPLACE, INTERNAL_FUNCTION_PARAM_PASSTHRU); }
static ZEND_NAMED_FUNCTION(replace_array) { replaces(REPLACE_ARRAY, INTERNAL_FUNCTION_PARAM_PASSTHRU); }

// Before any PHP thread copies the function table.
static void startup(void)
{
	static const struct {
		const char *name;
		zif_handler with;
	} wrapped[FUNCTIONS] = {
		{"array_multisort", multisort},
		{"preg_replace_callback", replace},
		{"preg_replace_callback_array", replace_array},
	};
	for (int i = 0; i < FUNCTIONS; i++) {
		zend_function *fn = zend_hash_str_find_ptr(CG(function_table), wrapped[i].name, strlen(wrapped[i].name));
		if (fn != NULL && fn->type == ZEND_INTERNAL_FUNCTION) {
			originals[i] = fn->internal_function.handler;
			fn->internal_function.handler = wrapped[i].with;
		}
	}
}

const cairo_extension cairo_one_at_a_time = {.startup = startup};
