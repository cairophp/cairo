// refused: warn_unused_result
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

char *kept;
void f(void) { OWN_TEXT(t); kept = text_span(&t); }
