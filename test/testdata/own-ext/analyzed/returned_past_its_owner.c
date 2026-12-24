// found: use-after-free
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

// A borrowed string returned by the function whose local owns it.
static zend_string *made(const char *bytes, size_t len)
{
	OWN_STR(s);
	str_set(&s, bytes, len);
	return str_of(&s);
}

size_t f(const char *bytes, size_t len)
{
	return ZSTR_LEN(made(bytes, len));
}
