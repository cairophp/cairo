// putenv() and getenv() on an environment of the PHP request's own, and the
// environment of a classic script as PHP-FPM gives it.
//
// PHP's putenv() writes the process's environment, and undoes it when the
// PHP request ends. The process is shared by all PHP threads, and libc's
// getenv(), which PHP itself calls at each request's start, takes no lock:
// a putenv() or the unsetenv() that undoes it, on one thread, while another
// reads, crashes the process. In classic mode every request is a PHP request,
// and Laravel's .env alone is 47 putenv() calls a request. So putenv() here
// changes only the PHP request's own table, which getenv() reads first: one
// request never sees what another set, and the process's environment is only
// read. What C libraries read from the environment (libpq, curl's proxies)
// does not see a putenv().
//
// In fiber and isolated mode one PHP request serves all the thread's
// requests, so its table would carry what one request set into the next.
// There the table is a request-local static (php/env.php): each request
// starts from what the thread set before its first one (server.php, an
// app's boot), and what it sets ends with it.
//
// Under PHP-FPM a request's CGI variables (REQUEST_METHOD, HTTP_HOST, ...) are
// its environment too: getenv() finds them before anything putenv() set, and
// getenv() with no name and $_ENV list them. A classic script's are what
// $_SERVER holds as it starts (cairo_cgi_env()), and a script that changes
// $_SERVER later does not change them, as under PHP-FPM.

#include <php.h>
#include <php_variables.h>
#include "env_hook.h"
#include "own.h"

static zif_handler original_getenv;
static void (*original_import)(zval *array);

// The changes: name => string, or null for a name it unset. In own, the PHP
// request's, or in local, the request-local static that cairo_env_local()
// named, which PHP frees itself.
REQUEST_VALS(own, 1);
REQUEST_PTR(zval *, local);
// The classic script's CGI variables: its $_SERVER as it started, shared
// with it (a write to $_SERVER separates it). No array while it has none.
REQUEST_VALS(cgi, 1);
// Or what makes them on first use, for a script served in C, whose
// $_SERVER PHP makes only when the script names it.
typedef void (*cgi_filler)(zval *array);
REQUEST_PTR(cgi_filler, cgi_fill);

static zval *changes_zval(void)
{
	return local != NULL ? local : own;
}

// The changes to read, or NULL when there are none.
static HashTable *changes(void)
{
	zval *z = changes_zval();
	return Z_TYPE_P(z) == IS_ARRAY ? Z_ARRVAL_P(z) : NULL;
}

// The CGI variables, or NULL when the script has none.
static HashTable *cgi_vars(void)
{
	if (Z_TYPE_P(cgi) != IS_ARRAY && cgi_fill != NULL) {
		// Filled aside: a fatal error on the way leaves no half of them.
		OWN_VAL(filled);
		array_init(val_of(&filled));
		cgi_fill(val_of(&filled));
		cgi_fill = NULL;
		val_move(cgi, &filled);
	}
	return Z_TYPE_P(cgi) == IS_ARRAY ? Z_ARRVAL_P(cgi) : NULL;
}

// The CGI variable name, as PHP-FPM has it. $_SERVER holds what PHP adds
// besides (PHP_SELF, and REQUEST_TIME and argv, which are no strings).
static zval *cgi_find(zend_string *name)
{
	if (zend_string_equals_literal(name, "PHP_SELF") || cgi_vars() == NULL) {
		return NULL;
	}
	zval *v = zend_hash_find(Z_ARRVAL_P(cgi), name);
	return v != NULL && Z_TYPE_P(v) == IS_STRING ? v : NULL;
}

// Lays the CGI variables, which there are, over array, as PHP-FPM does for
// $_ENV and getenv().
static void cgi_over(zval *array)
{
	zend_string *key;
	zval *v;
	EACH_STR_KEY_VAL(Z_ARRVAL_P(cgi), key, v) {
		if (key != NULL && Z_TYPE_P(v) == IS_STRING && !zend_string_equals_literal(key, "PHP_SELF")) {
			arr_put_shared_under(array, key, v);
		}
	}
}

static ZEND_NAMED_FUNCTION(cairo_putenv)
{
	char *setting;
	size_t len;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_STRING(setting, len)
	ZEND_PARSE_PARAMETERS_END();

	if (len == 0 || setting[0] == '=') {
		zend_argument_value_error(1, "must have a valid syntax");
		RETURN_THROWS();
	}
	zval *z = changes_zval();
	if (Z_TYPE_P(z) != IS_ARRAY) {
		val_drop(z);
		array_init(z);
	}
	// What other requests started from stays theirs.
	SEPARATE_ARRAY(z);
	const char *eq = memchr(setting, '=', len);
	size_t name = eq == NULL ? len : (size_t)(eq - setting);
	OWN_VAL(value);
	if (eq == NULL) {
		ZVAL_NULL(val_of(&value));   // no '=': unset it, as PHP's putenv() does
	} else {
		ZVAL_STRINGL(val_of(&value), eq + 1, len - name - 1);
	}
	arr_put_name(z, setting, name, &value);
	RETURN_TRUE;
}

// getenv() with no name: the process's environment, the request's changes
// over it, and the CGI variables over both.
static void getenv_all(zval *return_value)
{
	zend_string *key;
	zval *v;
	HashTable *table = changes();
	if (table == NULL && cgi_vars() == NULL) {
		return;
	}
	SEPARATE_ARRAY(return_value);
	if (table != NULL) {
		EACH_STR_KEY_VAL(table, key, v) {
			if (key == NULL) {
				continue;
			}
			if (Z_TYPE_P(v) == IS_NULL) {
				zend_symtable_del(Z_ARRVAL_P(return_value), key);
			} else {
				arr_put_shared_under(return_value, key, v);
			}
		}
	}
	if (Z_TYPE_P(cgi) == IS_ARRAY) {
		cgi_over(return_value);
	}
}

// getenv($name): a CGI variable first (as PHP-FPM's SAPI answers before the
// process), unless $local_only, then the request's changes, then the process.
static ZEND_NAMED_FUNCTION(cairo_getenv)
{
	zend_string *name = NULL;
	bool local_only = false;
	ZEND_PARSE_PARAMETERS_START(0, 2)
		Z_PARAM_OPTIONAL
		Z_PARAM_STR_OR_NULL(name)
		Z_PARAM_BOOL(local_only)
	ZEND_PARSE_PARAMETERS_END();

	if (name != NULL) {
		zval *v = local_only ? NULL : cgi_find(name);
		HashTable *table = changes();
		if (v == NULL && table != NULL) {
			v = zend_hash_find(table, name);
		}
		if (v != NULL) {
			if (Z_TYPE_P(v) != IS_STRING) {
				RETURN_FALSE;   // null: a name that was unset
			}
			// A string of the caller's own, as PHP's getenv() makes one for
			// each call: PHP's optimizer has getenv() down as returning a new
			// value, and code that the JIT compiled frees such a result
			// without looking at its count. The table's string, or the one
			// $_SERVER holds, is theirs to keep.
			RETURN_STRINGL(Z_STRVAL_P(v), Z_STRLEN_P(v));
		}
	}
	original_getenv(INTERNAL_FUNCTION_PARAM_PASSTHRU);
	if (name == NULL && Z_TYPE_P(return_value) == IS_ARRAY) {
		getenv_all(return_value);
	}
}

// What PHP fills $_ENV from: the process's environment, with a classic
// script's CGI variables over it.
static void cairo_import_env(zval *array)
{
	original_import(array);
	if (cgi_vars() != NULL) {
		cgi_over(array);
	}
}

void cairo_cgi_env_exchange(zval *other)
{
	val_swap(cgi, other);
}

// cairo_cgi_env(array $server): void
// The CGI variables of the classic script about to run: its $_SERVER.
PHP_FUNCTION(cairo_cgi_env)
{
	zval *server;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_ARRAY(server)
	ZEND_PARSE_PARAMETERS_END();
	val_share(cgi, server);
	// Where PHP's own C code looks for a header of the request: what the
	// client accepts (ob_gzhandler()), its browser (get_browser()).
	val_share(&PG(http_globals)[TRACK_VARS_SERVER], server);
	// $_ENV that this request already made has them too: the script reads
	// the one in the global symbol table, which shares its array with
	// PG(http_globals) until a write separates them.
	zval *env = zend_hash_str_find(&EG(symbol_table), "_ENV", sizeof("_ENV") - 1);
	if (env != NULL) {
		ZVAL_DEREF(env);
		if (Z_TYPE_P(env) == IS_ARRAY) {
			SEPARATE_ARRAY(env);
			cgi_over(env);
		}
	}
}

// cairo_env_local(string $class, string $property): void
// The changes live in that static property from now on, which the caller
// makes request-local; what was set until now is its value. Once in a PHP
// request, which can be all of the thread's: a later call changes nothing.
PHP_FUNCTION(cairo_env_local)
{
	zend_string *class_name, *name;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_STR(class_name)
		Z_PARAM_STR(name)
	ZEND_PARSE_PARAMETERS_END();
	if (local != NULL) {
		return;
	}
	zend_class_entry *ce = zend_lookup_class(class_name);
	if (ce == NULL) {
		zend_throw_error(NULL, "class %s does not exist", ZSTR_VAL(class_name));
		RETURN_THROWS();
	}
	zval *slot = zend_std_get_static_property(ce, name, BP_VAR_W);
	if (slot == NULL) {
		RETURN_THROWS();
	}
	if (Z_TYPE_P(own) == IS_ARRAY) {
		val_move(slot, own);
	}
	local = slot;
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_cgi_env, 0, 0, 1)
	ZEND_ARG_INFO(0, server)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_env_local, 0, 0, 2)
	ZEND_ARG_INFO(0, class)
	ZEND_ARG_INFO(0, property)
ZEND_END_ARG_INFO()

static const zend_function_entry env_functions[] = {
	PHP_FE(cairo_cgi_env, arginfo_cairo_cgi_env)
	PHP_FE(cairo_env_local, arginfo_cairo_env_local)
	PHP_FE_END
};

// Swaps the handlers at module startup, before any PHP thread copies the
// function table.
static void env_startup(void)
{
	zend_function *put = zend_hash_str_find_ptr(CG(function_table), "putenv", sizeof("putenv") - 1);
	zend_function *get = zend_hash_str_find_ptr(CG(function_table), "getenv", sizeof("getenv") - 1);
	if (put == NULL || get == NULL || put->type != ZEND_INTERNAL_FUNCTION || get->type != ZEND_INTERNAL_FUNCTION) {
		return;
	}
	original_getenv = get->internal_function.handler;
	get->internal_function.handler = cairo_getenv;
	put->internal_function.handler = cairo_putenv;
	original_import = php_import_environment_variables;
	php_import_environment_variables = cairo_import_env;
}

// What a putenv() makes after this, if any, goes with the PHP request's
// memory, and the layer forgets it then.
static void env_request_shutdown(void)
{
	val_drop(own);
	local = NULL;
	val_drop(cgi);
	cgi_fill = NULL;
}

void cairo_cgi_env_from(void (*fill)(zval *array))
{
	cgi_fill = fill;
}

const cairo_extension cairo_env_hook = {
	.startup = env_startup,
	.request_shutdown = env_request_shutdown,
	.functions = env_functions,
};
