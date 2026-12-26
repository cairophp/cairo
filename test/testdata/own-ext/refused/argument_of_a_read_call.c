// refused: discards 'const' | drops const
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

zval *f(const zend_execute_data *call) { return ZEND_CALL_ARG(call, 1); }
