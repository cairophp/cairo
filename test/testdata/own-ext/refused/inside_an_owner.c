// refused: poisoned
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

zval *f(void) { OWN_VAL(a); return &a.own_z_; }
