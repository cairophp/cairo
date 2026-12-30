#ifndef CAIRO_MAINCODE_H
#define CAIRO_MAINCODE_H

#include <php.h>

// The PHP functions of maincode.c, which mainthread.c registers.
PHP_FUNCTION(cairo_code_put);
PHP_FUNCTION(cairo_code_get);
PHP_FUNCTION(cairo_code_of);
PHP_FUNCTION(cairo_code_keep);
PHP_FUNCTION(cairo_code_load);
PHP_FUNCTION(cairo_code_declare);
PHP_FUNCTION(cairo_code_closure);
PHP_FUNCTION(cairo_code_variables);
PHP_FUNCTION(cairo_error_handler);

// The program begins on this thread: the code of its files is kept from here
// on, until cairo_code_put() has what its handlers lead to.
void cairo_code_begin(void);

// Ends a file's code, once it has run or nothing needs it: PHP's own steps
// but the last, which frees the op_array itself.
void cairo_code_end(zend_op_array *op);

// As the PHP request shuts down and no fiber is left: the files that this
// thread loaded are freed.
void cairo_code_shutdown(void);

#endif
