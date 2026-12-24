// refused: no efree() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(char *p) { efree(p); }
