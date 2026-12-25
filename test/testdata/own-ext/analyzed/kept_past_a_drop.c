// found: use-after-free
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

// A borrowed string in a variable of its own, read after its place let go.
size_t f(const char *bytes, size_t len)
{
	OWN_STR(s);
	str_set(&s, bytes, len);
	zend_string *kept = str_of(&s);
	str_drop(&s);
	return ZSTR_LEN(kept);
}
