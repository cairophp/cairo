// refused: no ZVAL_STR() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(zval *z, zend_string *s) { ZVAL_STR(z, s); }
