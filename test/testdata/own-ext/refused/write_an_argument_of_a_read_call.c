// refused: read-only
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(const zend_execute_data *call) { ZVAL_NULL(call_arg(call, 1)); }
