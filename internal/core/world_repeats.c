// What code does to the thread once and remembers in a static property.
// A stream wrapper, a stream filter and a class alias are the thread's: PHP
// has one table of each. The static that says "registered" is a world's, so
// the booted app of a second world, which starts with that static as
// declared, registers again, and PHP refuses the name: a warning, which a
// framework turns into an exception, or false.
//
// The same registration again is harmless: the name already stands for that
// class. So on a thread with worlds, registering a name for the class it has
// is a success and nothing more. Another class for the name is PHP's to
// refuse, as ever, and so is every registration on a thread without worlds.
//
// A constant (define(), const) cannot be treated so: opcache compiles both
// into an instruction of the VM, and a handler for one turns the JIT off.

#include <php.h>
#include <ext/standard/file.h>
#include <main/php_streams.h>

#include "world_repeats.h"
#include "worlds.h"

static zif_handler orig_wrapper, orig_filter, orig_alias;

// Per thread, in its PHP request's memory: the class each name was
// registered for since the thread has worlds. NULL until the first one.
static __thread HashTable *wrappers, *filters;

static zend_class_entry *class_named(const zval *name)
{
	return zend_lookup_class_ex(Z_STR_P(name), NULL, ZEND_FETCH_CLASS_NO_AUTOLOAD);
}

// Whether name stands for this class already, in phps, PHP's own table.
static bool again(const HashTable *seen, const HashTable *phps, const zval *name, const zval *class)
{
	if (seen == NULL || !cairo_worlds_on()) {
		return false;
	}
	const zend_class_entry *was = zend_hash_find_ptr(seen, Z_STR_P(name));
	return was != NULL && zend_hash_exists(phps, Z_STR_P(name)) && class_named(class) == was;
}

static void remember(HashTable **seen, const zval *name, const zval *class)
{
	zend_class_entry *ce = class_named(class);
	if (ce == NULL || !cairo_worlds_on()) {
		return;
	}
	if (*seen == NULL) {
		ALLOC_HASHTABLE(*seen);
		zend_hash_init(*seen, 8, NULL, NULL, 0);
	}
	zend_hash_update_ptr(*seen, Z_STR_P(name), ce);
}

// The first two arguments when both are strings, which is all that is asked
// here: anything else is the original function's to judge.
static bool two_names(zend_execute_data *execute_data, zval **first, zval **second)
{
	if (ZEND_NUM_ARGS() < 2) {
		return false;
	}
	*first = ZEND_CALL_ARG(execute_data, 1);
	*second = ZEND_CALL_ARG(execute_data, 2);
	return Z_TYPE_P(*first) == IS_STRING && Z_TYPE_P(*second) == IS_STRING;
}

static void register_once(INTERNAL_FUNCTION_PARAMETERS, zif_handler orig, HashTable **seen, const HashTable *phps)
{
	zval *name, *class;
	if (!two_names(execute_data, &name, &class)) {
		orig(INTERNAL_FUNCTION_PARAM_PASSTHRU);
		return;
	}
	if (again(*seen, phps, name, class)) {
		RETURN_TRUE;
	}
	orig(INTERNAL_FUNCTION_PARAM_PASSTHRU);
	if (Z_TYPE_P(return_value) == IS_TRUE) {
		remember(seen, name, class);
	}
}

// stream_wrapper_register(string $protocol, string $class, int $flags = 0): bool
static ZEND_NAMED_FUNCTION(cairo_stream_wrapper_register)
{
	register_once(INTERNAL_FUNCTION_PARAM_PASSTHRU, orig_wrapper, &wrappers, php_stream_get_url_stream_wrappers_hash());
}

// stream_filter_register(string $filter_name, string $class): bool
static ZEND_NAMED_FUNCTION(cairo_stream_filter_register)
{
	register_once(INTERNAL_FUNCTION_PARAM_PASSTHRU, orig_filter, &filters, php_get_stream_filters_hash());
}

// class_alias(string $class, string $alias, bool $autoload = true): bool
// PHP's class table says what an alias stands for, so no table is kept.
static ZEND_NAMED_FUNCTION(cairo_class_alias)
{
	zval *class, *alias;
	if (cairo_worlds_on() && two_names(execute_data, &class, &alias)) {
		const zend_class_entry *has = class_named(alias);
		if (has != NULL && has == class_named(class)) {
			RETURN_TRUE;
		}
	}
	orig_alias(INTERNAL_FUNCTION_PARAM_PASSTHRU);
}

static zif_handler wrap(const char *name, size_t len, zif_handler handler)
{
	zend_function *fn = zend_hash_str_find_ptr(CG(function_table), name, len);
	if (fn == NULL || fn->type != ZEND_INTERNAL_FUNCTION) {
		return NULL;
	}
	zif_handler was = fn->internal_function.handler;
	fn->internal_function.handler = handler;
	return was;
}

void cairo_world_repeats_startup(void)
{
	orig_wrapper = wrap(ZEND_STRL("stream_wrapper_register"), cairo_stream_wrapper_register);
	wrap(ZEND_STRL("stream_register_wrapper"), cairo_stream_wrapper_register);  // its alias
	orig_filter = wrap(ZEND_STRL("stream_filter_register"), cairo_stream_filter_register);
	orig_alias = wrap(ZEND_STRL("class_alias"), cairo_class_alias);
}

static void forget(HashTable **seen)
{
	if (*seen != NULL) {
		zend_hash_destroy(*seen);
		FREE_HASHTABLE(*seen);
		*seen = NULL;
	}
}

void cairo_world_repeats_shutdown(void)
{
	forget(&wrappers);
	forget(&filters);
}

void cairo_world_repeats_request_end(void)
{
	wrappers = filters = NULL;
}
