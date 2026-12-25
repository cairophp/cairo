// refused: incompatible type
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

struct named { str_slot name; };
void f(struct named *thing, zend_string *borrowed) { thing->name = borrowed; }
