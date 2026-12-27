// What a thread has once and code sets for a few statements: a setting of
// PHP's, the switch of libxml's errors, the encoding of mbstring, the seed
// of the random numbers, the collector. A library sets it, works with no
// wait and puts back what it found, and counts on nothing running in
// between. That held until a fiber could be made to give way (time slices):
// another request then ran inside the block, found the block's value as the
// one to put back, and the thread kept it. A fiber that changed one of
// these keeps its turn until it waits (cairo_fiber_keeps_turn()), so such a
// block runs in one piece, as it does with no slices. A call that changed
// nothing, where the function says so, keeps none: a framework that sets
// what is already there for every request is sliced as before.

#include <php.h>

#include "set_and_restore.h"
#include "own.h"

// name, and what tells a call that sets: the number of the argument whose
// value the function answers the one before of (the two the same: nothing
// changed), 0 for any argument at all, -1 for every call.
#define SETTERS(X) \
	X(ini_set, 2) X(ini_alter, 2) X(set_include_path, 1) X(bcscale, 1) \
	X(libxml_use_internal_errors, 1) X(ini_restore, 0) \
	X(libxml_disable_entity_loader, -1) X(libxml_set_external_entity_loader, 0) \
	X(libxml_set_streams_context, 0) X(stream_context_set_default, 0) \
	X(mb_internal_encoding, 0) X(mb_substitute_character, 0) \
	X(mb_regex_encoding, 0) X(mb_regex_set_options, 0) X(mb_language, 0) \
	X(mb_detect_order, 0) X(mb_http_output, 0) X(iconv_set_encoding, 0) \
	X(date_default_timezone_set, 0) X(setlocale, 0) X(mysqli_report, 0) \
	X(mt_srand, -1) X(srand, -1) X(gc_enable, -1) X(gc_disable, -1)

// Whether the answer of a call, the value before, is what the call set. A
// setting is a string, so its new value is compared as one; false for what
// is no boolean is a call that failed, and null read the value.
static bool as_it_was(const zval *before, zval *set)
{
	if (Z_TYPE_P(before) == IS_STRING) {
		OWN_STR(text);
		str_new(&text, zval_get_string, set);
		return zend_string_equals(str_of(&text), Z_STR_P(before));
	}
	if (Z_TYPE_P(set) == IS_NULL) {
		return true;
	}
	if (Z_TYPE_P(before) == IS_FALSE || Z_TYPE_P(before) == IS_TRUE) {
		return Z_TYPE_P(set) == Z_TYPE_P(before) || (Z_TYPE_P(set) != IS_FALSE && Z_TYPE_P(set) != IS_TRUE);
	}
	return Z_TYPE_P(before) == IS_LONG && Z_TYPE_P(set) == IS_LONG && Z_LVAL_P(before) == Z_LVAL_P(set);
}

// After the function itself: the fiber keeps its turn when the call set
// something. A call that threw set nothing.
static void changed_by(zend_execute_data *execute_data, const zval *return_value, int tells)
{
	uint32_t args = ZEND_CALL_NUM_ARGS(execute_data);
	if (EG(exception) != NULL || (tells >= 0 && args == 0)) {
		return;
	}
	if (tells > 0 && args >= (uint32_t)tells && as_it_was(return_value, ZEND_CALL_ARG(execute_data, tells))) {
		return;
	}
	cairo_fiber_keeps_turn();
}

#define SETTER(name, tells) \
	static zif_handler own_##name; \
	static ZEND_NAMED_FUNCTION(kept_##name) \
	{ \
		own_##name(INTERNAL_FUNCTION_PARAM_PASSTHRU); \
		changed_by(execute_data, return_value, tells); \
	}
SETTERS(SETTER)
#undef SETTER

static void wrap(const char *name, size_t len, zif_handler *own, zif_handler kept)
{
	zend_function *fn = zend_hash_str_find_ptr(CG(function_table), name, len);
	if (fn != NULL && fn->type == ZEND_INTERNAL_FUNCTION) {
		*own = fn->internal_function.handler;
		fn->internal_function.handler = kept;
	}
}

// At module startup, before a thread copies the function table.
static void wrap_setters(void)
{
#define SETTER(name, tells) wrap(#name, sizeof(#name) - 1, &own_##name, kept_##name);
	SETTERS(SETTER)
#undef SETTER
}

const cairo_extension cairo_set_and_restore = {.startup = wrap_setters};
