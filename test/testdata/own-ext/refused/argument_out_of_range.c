// refused: OWN_ARGS
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(void) { OWN_ARGS(args, 2); ZVAL_LONG(arg(args, 2), 1); }
