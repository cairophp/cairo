// refused: no ZVAL_OBJ() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(zval *z, zend_object *o) { ZVAL_OBJ(z, o); }
