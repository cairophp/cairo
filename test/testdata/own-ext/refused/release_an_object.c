// refused: no OBJ_RELEASE() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(zend_object *o) { OBJ_RELEASE(o); }
