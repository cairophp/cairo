// refused: address of local variable | address of stack memory
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

zval *f(void) { OWN_VAL(v); ZVAL_LONG(val_of(&v), 1); return val_of(&v); }
