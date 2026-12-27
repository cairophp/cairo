// refused: MAKES_OBJ_was_not_said_of_borrowed
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

static zend_object *borrowed(zval *z) { return Z_OBJ_P(z); }
void f(zval *z) { OWN_OBJ(o); obj_new(&o, borrowed, z); }
