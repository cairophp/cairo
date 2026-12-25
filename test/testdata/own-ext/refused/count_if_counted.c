// refused: no Z_TRY_ADDREF_P() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(zval *z) { Z_TRY_ADDREF_P(z); }
