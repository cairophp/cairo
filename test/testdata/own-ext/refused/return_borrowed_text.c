// refused: address of local variable | address of stack memory
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

smart_str *f(void) { OWN_TEXT(t); return text_of(&t); }
