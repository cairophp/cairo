// refused: no zval_ptr_dtor_nogc() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(zval *z) { zval_ptr_dtor_nogc(z); }
