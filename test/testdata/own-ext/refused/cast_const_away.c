// refused: discards 'const' | drops const
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

char *f(zend_string *s) { return (char *)ZSTR_VAL(s); }
