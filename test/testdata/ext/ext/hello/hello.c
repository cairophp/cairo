#ifdef HAVE_CONFIG_H
#include "config.h"
#endif
#include "php.h"
#include "ext/standard/info.h"

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_hello_world, 0, 0, IS_STRING, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_MODULE_GLOBALS(hello)
	zend_long calls;
ZEND_END_MODULE_GLOBALS(hello)

ZEND_DECLARE_MODULE_GLOBALS(hello)
#define HELLO_G(v) ZEND_MODULE_GLOBALS_ACCESSOR(hello, v)

PHP_FUNCTION(hello_world)
{
	ZEND_PARSE_PARAMETERS_NONE();
	HELLO_G(calls)++;
	RETURN_STR(zend_strpprintf(0, "hello %ld", (long) HELLO_G(calls)));
}

static const zend_function_entry hello_functions[] = {
	PHP_FE(hello_world, arginfo_hello_world)
	PHP_FE_END
};

static PHP_GINIT_FUNCTION(hello)
{
#if defined(COMPILE_DL_HELLO) && defined(ZTS)
	ZEND_TSRMLS_CACHE_UPDATE();
#endif
	hello_globals->calls = 0;
}

PHP_RINIT_FUNCTION(hello)
{
#if defined(ZTS) && defined(COMPILE_DL_HELLO)
	ZEND_TSRMLS_CACHE_UPDATE();
#endif
	HELLO_G(calls) = 0;
	return SUCCESS;
}

PHP_MINFO_FUNCTION(hello)
{
	php_info_print_table_start();
	php_info_print_table_row(2, "hello support", "enabled");
	php_info_print_table_end();
}

zend_module_entry hello_module_entry = {
	STANDARD_MODULE_HEADER,
	"hello",
	hello_functions,
	NULL,
	NULL,
	PHP_RINIT(hello),
	NULL,
	PHP_MINFO(hello),
	"0.1.0",
	PHP_MODULE_GLOBALS(hello),
	PHP_GINIT(hello),
	NULL,
	NULL,
	STANDARD_MODULE_PROPERTIES_EX
};

#ifdef COMPILE_DL_HELLO
# ifdef ZTS
ZEND_TSRMLS_CACHE_DEFINE()
# endif
ZEND_GET_MODULE(hello)
#endif
