// refused: incompatible type
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

struct gathered { text_slot held; };
void f(struct gathered *g, smart_str built) { g->held = built; }
