#ifndef CAIRO_RUNTIME_LOG_H
#define CAIRO_RUNTIME_LOG_H

#include <php.h>

// cairo_log(string $line): void
// A line of Cairo's own PHP code for PHP's log, where error_log() with one
// argument writes: an exception that a request did not catch, a cleanup that
// failed. Not error_log() itself, which php.ini can disable: the code that
// reports a request's failure must not fail for it. It writes to the log
// that php.ini names and does nothing else of error_log()'s (no mail, no
// file by its name).
PHP_FUNCTION(cairo_log);

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_log, 0, 0, 1)
	ZEND_ARG_INFO(0, line)
ZEND_END_ARG_INFO()

#endif
