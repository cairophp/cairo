#ifndef CAIRO_EXECUTED_LINE_H
#define CAIRO_EXECUTED_LINE_H

#include <php.h>

// Finds PHP's own zend_get_executed_lineno(), at module startup.
zend_result cairo_executed_line_startup(void);

#endif
