// refused: no smart_str_free() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

struct gathered { text_slot held; };
void f(struct gathered *g) { smart_str_free(text_of(&g->held)); }
