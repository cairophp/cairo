// refused: no zend_hash_destroy() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(HashTable *t) { zend_hash_destroy(t); }
