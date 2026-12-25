// refused: no erealloc() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

char *f(char *p) { return erealloc(p, 64); }
