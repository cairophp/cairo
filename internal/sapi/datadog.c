// Datadog's tracer on a thread whose PHP request lives on. See datadog.h.

#include <string.h>

#include <php.h>

#include "datadog.h"
#include "own.h"

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_datadog_none, 0, 0, 0)
ZEND_END_ARG_INFO()

// The setting name of the tracer is value for the PHP request that runs,
// as ini_set() sets one.
static void set(const char *name, const char *value)
{
	OWN_STR(setting);
	str_set(&setting, name, strlen(name));
	zend_alter_ini_entry_chars(str_of(&setting), value, strlen(value), PHP_INI_USER, PHP_INI_STAGE_RUNTIME);
}

// cairo_datadog_lives_on(): void
// What Datadog documents for a script that lives on: no root span for the
// PHP request, which here is the thread's, and a trace is sent when its own
// root closes. Not ini_set(), which php.ini can disable: the tracer would
// then keep every trace of a thread until the thread ends.
static PHP_FUNCTION(cairo_datadog_lives_on)
{
	ZEND_PARSE_PARAMETERS_NONE();
	set("datadog.trace.generate_root_span", "0");
	set("datadog.trace.auto_flush_enabled", "1");
}

static const zend_function_entry datadog_functions[] = {
	PHP_FE(cairo_datadog_lives_on, arginfo_cairo_datadog_none)
	PHP_FE_END
};

const cairo_extension cairo_datadog = {
	.functions = datadog_functions,
};
