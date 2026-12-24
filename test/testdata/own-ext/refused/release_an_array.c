// refused: no zend_array_release() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(zend_array *a) { zend_array_release(a); }
