// refused: no ZVAL_COPY() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(zval *to, zval *from) { ZVAL_COPY(to, from); }
