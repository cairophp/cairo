// refused: read-only
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(zend_string *s) { ZSTR_VAL(s)[0] = 1; }
