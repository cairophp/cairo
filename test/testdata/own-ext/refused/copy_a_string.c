// refused: no zend_string_copy() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

zend_string *f(zend_string *s) { return zend_string_copy(s); }
