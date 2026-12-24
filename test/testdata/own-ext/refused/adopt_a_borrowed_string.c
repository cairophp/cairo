// refused: MAKES_STR_was_not_said_of_borrowed
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

static zend_string *borrowed(zval *z) { return Z_STR_P(z); }
void f(zval *z) { OWN_STR(s); str_new(&s, borrowed, z); }
