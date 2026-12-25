// refused: no add_next_index_zval() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(zval *array, zval *v) { add_next_index_zval(array, v); }
