// refused: no GC_DELREF() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(zend_object *o) { GC_DELREF(o); }
