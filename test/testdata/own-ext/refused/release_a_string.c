// refused: no zend_string_release() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(zend_string *s) { zend_string_release(s); }
