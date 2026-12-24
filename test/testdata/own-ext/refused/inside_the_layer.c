// refused: poisoned
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

size_t f(size_t i) { return own_index_(i, 4); }
