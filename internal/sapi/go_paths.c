// The file names that PHP code gives and Go opens. See go_paths.h.

#include <string.h>

#include <php.h>

#include "go_paths.h"
#include "tls_options.h"
#include "own.h"

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_cairo_tls_paths, 0, 1, IS_ARRAY, 0)
	ZEND_ARG_TYPE_INFO(0, options, IS_ARRAY, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_cairo_go_file, 0, 2, IS_STRING, 0)
	ZEND_ARG_TYPE_INFO(0, option, IS_STRING, 0)
	ZEND_ARG_TYPE_INFO(0, name, IS_STRING, 0)
	ZEND_ARG_TYPE_INFO_WITH_DEFAULT_VALUE(0, confined, _IS_BOOL, 0, "true")
ZEND_END_ARG_INFO()

// name as Go must be given it, in path (MAXPATHLEN bytes): absolute, by the
// directory this thread's PHP code is in, and inside open_basedir where
// confined says that PHP checks such a name. Returns what is wrong with one
// that cannot go. The steps are those of PHP's own check of a
// certificate's file (php_openssl_check_path_ex()), but that the name is
// not looked up: `.` and `..` are taken out of it as it is written, which is
// how Go cleans a name before it opens one, so the name that is checked is
// the name that is opened. A link in it is followed by whoever opens the
// file, when it does, which for a name that is kept (a gRPC client's) is
// later, and a link that was moved meanwhile (a release's, a rotated
// secret's) then leads where it leads now. open_basedir looks the name up
// for its own check.
static const char *absolute(const zend_string *name, bool confined, bool warns, char *path)
{
	if (zend_str_has_nul_byte(name)) {
		return "the path must not contain any null bytes";
	}
	if (expand_filepath_with_mode(ZSTR_VAL(name), path, NULL, 0, CWD_EXPAND) == NULL) {
		return "the path must be a valid file path";
	}
	if (confined && php_check_open_basedir_ex(path, warns) != 0) {
		return "open_basedir restriction in effect";
	}
	return NULL;
}

// The first option that cannot go, and why.
static void refuse(zval *options, const char *name, const char *why)
{
	if (zend_hash_str_exists(Z_ARRVAL_P(options), "refused", sizeof("refused") - 1)) {
		return;
	}
	OWN_STR(said);
	str_new(&said, zend_strpprintf, 0, "%s: %s", name, why);
	arr_put_str(options, "refused", &said);
}

// The option name, a file's or a directory's, as Go must be given it. False
// where it names none. A value that is no string is refused here: an object
// would cross as the JSON text that it makes of itself, which Go reads into
// a string.
static bool path_of(zval *options, const char *name, bool confined, bool warns)
{
	size_t len = strlen(name);
	zval *val = zend_hash_str_find(Z_ARRVAL_P(options), name, len);
	if (val != NULL) {
		ZVAL_DEREF(val);
	}
	if (val == NULL || Z_TYPE_P(val) == IS_NULL) {
		return false;
	}
	if (Z_TYPE_P(val) != IS_STRING) {
		refuse(options, name, "must be a string");
		return false;
	}
	if (Z_STRLEN_P(val) == 0) {
		return false;
	}
	// Held, and val is not read again: PHP's warning can run the app's
	// error handler.
	OWN_STR(given);
	str_share(&given, Z_STR_P(val));
	char path[MAXPATHLEN];
	const char *why = absolute(str_of(&given), confined, warns, path);
	if (why != NULL) {
		refuse(options, name, why);
		return true;
	}
	OWN_STR(whole);
	str_set(&whole, path, strlen(path));
	arr_put_str_key(options, name, len, &whole);
	return true;
}

void cairo_tls_paths(zval *options, bool warns)
{
	path_of(options, "cafile", false, warns);
	path_of(options, "capath", false, warns);
	if (path_of(options, "local_cert", true, warns)) {
		path_of(options, "local_pk", true, warns);
	}
}

// cairo_tls_paths(array $options): array
// The options of a TLS client as Cairo's own PHP code hands them to Go,
// with php.ini's authorities where they name none, as a stream's have
// them, and their file names made what Go must be given (cairo_tls_paths()).
// It warns of nothing: its caller throws what Go answers to "refused".
static PHP_FUNCTION(cairo_tls_paths)
{
	zval *options;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_ARRAY(options)
	ZEND_PARSE_PARAMETERS_END();
	OWN_ARR(copy);
	arr_copy(&copy, Z_ARRVAL_P(options));
	val_set_arr(return_value, &copy);
	cairo_tls_ini_roots(return_value);
	cairo_tls_paths(return_value, false);
}

// cairo_go_file(string $option, string $name, bool $confined = true): string
// The file that an option of Cairo's own names, as Go must be given it; ''
// names none. One that cannot go is a ValueError that says why, which its
// caller throws on as the exception of its own API.
static PHP_FUNCTION(cairo_go_file)
{
	zend_string *option, *name;
	bool confined = true;
	ZEND_PARSE_PARAMETERS_START(2, 3)
		Z_PARAM_STR(option)
		Z_PARAM_STR(name)
		Z_PARAM_OPTIONAL
		Z_PARAM_BOOL(confined)
	ZEND_PARSE_PARAMETERS_END();
	if (ZSTR_LEN(name) == 0) {
		RETURN_EMPTY_STRING();
	}
	char path[MAXPATHLEN];
	const char *why = absolute(name, confined, false, path);
	if (why != NULL) {
		zend_value_error("%s: %s", ZSTR_VAL(option), why);
		RETURN_THROWS();
	}
	RETURN_STRING(path);
}

static const zend_function_entry go_paths_functions[] = {
	PHP_FE(cairo_tls_paths, arginfo_cairo_tls_paths)
	PHP_FE(cairo_go_file, arginfo_cairo_go_file)
	PHP_FE_END
};

const cairo_extension cairo_go_paths = {
	.functions = go_paths_functions,
};
