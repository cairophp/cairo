// PHP's log for Cairo's own PHP code. See runtime_log.h.

#include <php.h>

#include "runtime_log.h"
#include "own.h"

PHP_FUNCTION(cairo_log)
{
	zend_string *line;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_STR(line)
	ZEND_PARSE_PARAMETERS_END();
	php_log_err(ZSTR_VAL(line));
}
