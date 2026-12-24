// refused: no RETURN_STR() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

PHP_FUNCTION(f) { zend_string *s = ZSTR_EMPTY_ALLOC(); RETURN_STR(s); }
