// refused: no pestrdup() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

char *f(const char *text) { return pestrdup(text, 1); }
