// See code_loaders.h.
#include <php.h>
#include <zend_execute.h>
#include <zend_operators.h>
#if PHP_VERSION_ID >= 80600
#include <zend_autoload.h>
#endif

#include "code_loaders.h"
#include "own.h"

REQUEST_VALS(own, 1);   // the script's, an array of callables; UNDEF outside every script

static zend_class_entry *(*load_as_php)(zend_string *name, zend_string *lower);
static zif_handler register_as_php, unregister_as_php, functions_as_php;

void cairo_code_loaders_exchange(zval *list)
{
	val_swap(&own[0], list);
}

static bool in_script(void)
{
	return Z_TYPE(own[0]) == IS_ARRAY;
}

static zend_class_entry *load(zend_string *name, zend_string *lower)
{
	zend_class_entry *ce = load_as_php(name, lower);
	if (ce != NULL || EG(exception) != NULL || !in_script()) {
		return ce;
	}
	OWN_VAL(argument);
	val_set_str_shared(&argument, name);
	zval *loader;
	EACH_VAL(Z_ARRVAL(own[0]), loader) {   // a loader can register another, or go
		OWN_VAL(result);
		call_user_function(NULL, NULL, loader, val_out(&result), 1, val_of(&argument));
		if (EG(exception) != NULL) {
			return NULL;
		}
		ce = zend_hash_find_ptr(EG(class_table), lower);
		if (ce != NULL) {
			return ce;
		}
	}
	return NULL;
}

// Where a loader is in the script's list, or -1.
static zend_long place_of(zval *loader)
{
	zval *have;
	zend_ulong at;
	zend_string *key;
	EACH_KEY_VAL(Z_ARRVAL(own[0]), at, key, have) {
		(void)key;
		if (zend_is_identical(have, loader)) {
			return (zend_long)at;
		}
	}
	return -1;
}

// A callable is kept in one form, so that the one a script takes off is
// found: 'Class::method' and ['Class', 'method'] are the same loader to PHP.
static void as_kept(zval *to, zval *loader)
{
	const char *colons;
	if (Z_TYPE_P(loader) == IS_STRING && (colons = strstr(Z_STRVAL_P(loader), "::")) != NULL) {
		array_init(to);
		OWN_VAL(part);
		ZVAL_STRINGL(val_of(&part), Z_STRVAL_P(loader), (size_t)(colons - Z_STRVAL_P(loader)));
		arr_push(to, &part);
		ZVAL_STRING(val_of(&part), colons + 2);
		arr_push(to, &part);
		return;
	}
	val_share(to, loader);
}

// spl_autoload_register(?callable $callback = null, bool $throw = true, bool $prepend = false): bool
static ZEND_NAMED_FUNCTION(register_loader)
{
	if (!in_script() || ZEND_NUM_ARGS() == 0 || Z_TYPE_P(ZEND_CALL_ARG(execute_data, 1)) == IS_NULL) {
		register_as_php(INTERNAL_FUNCTION_PARAM_PASSTHRU);
		return;
	}
	zend_fcall_info fci;
	zend_fcall_info_cache fcc;
	bool throws = true, prepend = false;
	ZEND_PARSE_PARAMETERS_START(1, 3)
		Z_PARAM_FUNC(fci, fcc)
		Z_PARAM_OPTIONAL
		Z_PARAM_BOOL(throws)
		Z_PARAM_BOOL(prepend)
	ZEND_PARSE_PARAMETERS_END();
	(void)throws;
	OWN_VAL(loader);
	as_kept(val_of(&loader), &fci.function_name);
	if (place_of(val_of(&loader)) >= 0) {
		RETURN_TRUE;
	}
	if (!prepend) {
		SEPARATE_ARRAY(&own[0]);
		arr_push(&own[0], &loader);
		RETURN_TRUE;
	}
	OWN_VAL(list);
	array_init(val_of(&list));
	arr_push(val_of(&list), &loader);
	zval *have;
	EACH_VAL(Z_ARRVAL(own[0]), have) {
		OWN_VAL(copy);
		val_share(&copy, have);
		arr_push(val_of(&list), &copy);
	}
	val_move(&own[0], &list);
	RETURN_TRUE;
}

// spl_autoload_unregister(callable $callback): bool
static ZEND_NAMED_FUNCTION(unregister_loader)
{
	if (in_script() && ZEND_NUM_ARGS() == 1) {
		OWN_VAL(loader);
		as_kept(val_of(&loader), ZEND_CALL_ARG(execute_data, 1));
		zend_long at = place_of(val_of(&loader));
		if (at >= 0) {
			SEPARATE_ARRAY(&own[0]);
			zend_hash_index_del(Z_ARRVAL(own[0]), (zend_ulong)at);
			RETURN_TRUE;
		}
	}
	unregister_as_php(INTERNAL_FUNCTION_PARAM_PASSTHRU);
}

// spl_autoload_functions(): array
static ZEND_NAMED_FUNCTION(loaders)
{
	functions_as_php(INTERNAL_FUNCTION_PARAM_PASSTHRU);
	if (!in_script() || Z_TYPE_P(return_value) != IS_ARRAY) {
		return;
	}
	SEPARATE_ARRAY(return_value);
	zval *have;
	EACH_VAL(Z_ARRVAL(own[0]), have) {
		OWN_VAL(copy);
		val_share(&copy, have);
		arr_push(return_value, &copy);
	}
}

static zif_handler wrap(const char *name, size_t len, zif_handler handler)
{
	zend_function *fn = zend_hash_str_find_ptr(CG(function_table), name, len);
	if (fn == NULL) {
		return NULL;   // disable_functions
	}
	zif_handler was = fn->internal_function.handler;
	fn->internal_function.handler = handler;
	return was;
}

void cairo_code_loaders_startup(void)
{
	register_as_php = wrap(ZEND_STRL("spl_autoload_register"), register_loader);
	unregister_as_php = wrap(ZEND_STRL("spl_autoload_unregister"), unregister_loader);
	functions_as_php = wrap(ZEND_STRL("spl_autoload_functions"), loaders);
	load_as_php = zend_autoload;
	zend_autoload = load;
}
