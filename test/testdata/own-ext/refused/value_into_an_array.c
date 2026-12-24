// refused: no add_assoc_zval() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(zval *array, zval *v) { add_assoc_zval(array, "key", v); }
