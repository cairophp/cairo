// refused: FILLS_STR_was_not_said_of_names
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

static void names(zend_string **out, zval *z) { *out = Z_STR_P(z); }
void f(zval *z) { OWN_STR(s); names(str_filled_by(&s, names), z); }
