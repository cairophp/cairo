// refused: no FREE_HASHTABLE() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(HashTable *t) { FREE_HASHTABLE(t); }
