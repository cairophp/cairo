// refused: no RETURN_COPY() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

PHP_FUNCTION(f) { zval *from = ZEND_CALL_ARG(execute_data, 1); RETURN_COPY(from); }
