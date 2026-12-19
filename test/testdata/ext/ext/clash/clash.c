#ifdef HAVE_CONFIG_H
#include "config.h"
#endif
#include "php.h"
#include "ext/standard/info.h"
#include <netdb.h>

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_clash_world, 0, 0, IS_STRING, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_MODULE_GLOBALS(clash)
	zend_long calls;
ZEND_END_MODULE_GLOBALS(clash)

ZEND_DECLARE_MODULE_GLOBALS(clash)
#define CLASH_G(v) ZEND_MODULE_GLOBALS_ACCESSOR(clash, v)

PHP_FUNCTION(clash_world)
{
	ZEND_PARSE_PARAMETERS_NONE();
	CLASH_G(calls)++;
	RETURN_STR(zend_strpprintf(0, "clash %ld", (long) CLASH_G(calls)));
}

static const zend_function_entry clash_functions[] = {
	PHP_FE(clash_world, arginfo_clash_world)
	PHP_FE_END
};

static PHP_GINIT_FUNCTION(clash)
{
#if defined(COMPILE_DL_CLASH) && defined(ZTS)
	ZEND_TSRMLS_CACHE_UPDATE();
#endif
	clash_globals->calls = 0;
}

PHP_RINIT_FUNCTION(clash)
{
#if defined(ZTS) && defined(COMPILE_DL_CLASH)
	ZEND_TSRMLS_CACHE_UPDATE();
#endif
	CLASH_G(calls) = 0;
	return SUCCESS;
}

PHP_MINFO_FUNCTION(clash)
{
	php_info_print_table_start();
	php_info_print_table_row(2, "clash support", "enabled");
	php_info_print_table_end();
}

zend_module_entry clash_module_entry = {
	STANDARD_MODULE_HEADER,
	"clash",
	clash_functions,
	NULL,
	NULL,
	PHP_RINIT(clash),
	NULL,
	PHP_MINFO(clash),
	"0.1.0",
	PHP_MODULE_GLOBALS(clash),
	PHP_GINIT(clash),
	NULL,
	NULL,
	STANDARD_MODULE_PROPERTIES_EX
};

#ifdef COMPILE_DL_CLASH
# ifdef ZTS
ZEND_TSRMLS_CACHE_DEFINE()
# endif
ZEND_GET_MODULE(clash)
#endif

/* Two definitions that the builder refuses (.github/workflows/ci.yml): libc's
 * getaddrinfo(), which in a static link would answer every lookup of the
 * process in place of libc's, and a name of Cairo's own. */
int getaddrinfo(const char *node, const char *service, const struct addrinfo *hints, struct addrinfo **res)
{
	(void) node;
	(void) service;
	(void) hints;
	*res = NULL;
	return EAI_FAIL;
}

int cairo_clash_probe(void)
{
	return 1;
}
