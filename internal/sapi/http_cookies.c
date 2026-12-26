// A Cookie header as $_COOKIE has it, by PHP's own rules. PHP parses the
// header only for the request it starts itself, so for the requests of
// fiber and isolated mode this walks the header as PHP's
// php_default_treat_data() does and registers each cookie with PHP's own
// php_register_variable_safe(), which has the rules that matter: a name is
// not decoded (a client could spell __Host-x as __%48ost-x), spaces and
// dots in it become "_", "a[b]" builds an array, a name that only becomes
// __Host- or __Secure- that way is dropped, and of two cookies with one
// name the first stays.

#include "http_cookies.h"

#include <ctype.h>
#include <string.h>

#include <main/SAPI.h>
#include <main/php_globals.h>
#include <main/php_reentrancy.h>
#include <main/php_variables.h>
#include <ext/standard/url.h>

#include "own.h"

// Registers the cookies of header in cookies and reports whether it left
// some out: PHP reads max_input_vars of them and no more, so that a header
// of very many names cannot keep the thread busy.
static bool register_cookies(char *header, zval *cookies)
{
	zend_long count = 0;
	char *state = NULL;
	for (char *var = php_strtok_r(header, ";", &state); var != NULL; var = php_strtok_r(NULL, ";", &state)) {
		char *val = strchr(var, '=');
		while (isspace((unsigned char)*var)) {
			var++;
		}
		if (var == val || *var == '\0') {
			continue;
		}
		if (++count > PG(max_input_vars)) {
			return true;
		}
		size_t len = 0;
		if (val != NULL) {
			*val++ = '\0';
			len = php_raw_url_decode(val, strlen(val));
		}
		php_register_variable_safe(var, val != NULL ? val : "", len, cookies);
	}
	return false;
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_cairo_cookies, 0, 1, IS_ARRAY, 0)
	ZEND_ARG_TYPE_INFO(0, header, IS_STRING, 0)
ZEND_END_ARG_INFO()

static PHP_FUNCTION(cairo_cookies)
{
	zend_string *header;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_STR(header)
	ZEND_PARSE_PARAMETERS_END();

	// PHP keeps the first of two cookies with one name only in the array
	// that is its own of the request, so ours stands in for it meanwhile,
	// and PHP's own is this function's until it is back in its place. The
	// warning for too many comes after; one for a name that is nested too
	// deep comes in between, and with it the app's error handler.
	zval *phps = &PG(http_globals)[TRACK_VARS_COOKIE];
	OWN_VAL(cookies);
	array_init(val_out(&cookies));
	val_swap(&cookies, phps);
	// The header and its end, which the walk cuts into names and values.
	size_t len = ZSTR_LEN(header);
	OWN_MEM(char, copy);
	mem_new(copy, len + 1);
	mem_write(copy, 0, ZSTR_VAL(header), len);
	mem_at(copy, len) = '\0';
	bool more = register_cookies(&mem_at(copy, 0), phps);
	val_swap(&cookies, phps);
	val_move(return_value, &cookies);
	if (more) {
		php_error_docref(NULL, E_WARNING, "Input variables exceeded " ZEND_LONG_FMT ". To increase the limit change max_input_vars in php.ini.", PG(max_input_vars));
	}
}

static const zend_function_entry cairo_http_cookies_functions[] = {
	PHP_FE(cairo_cookies, arginfo_cairo_cookies)
	PHP_FE_END
};

const cairo_extension cairo_http_cookies = {.functions = cairo_http_cookies_functions};
