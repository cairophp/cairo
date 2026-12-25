// refused: poisoned
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

struct gathered { text_slot held; };
size_t f(struct gathered *g) { return g->held.own_t_.a; }
