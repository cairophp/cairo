// refused: MAKES_MEM_was_not_said_of_names
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

static zend_long *names(void) { return NULL; }
void f(void) { OWN_MEM(zend_long, one); mem_made(one, names); }
