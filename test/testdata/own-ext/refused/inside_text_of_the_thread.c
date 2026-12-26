// refused: poisoned
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

REQUEST_TEXT(built);
size_t f(void) { return built.own_t_.a; }
