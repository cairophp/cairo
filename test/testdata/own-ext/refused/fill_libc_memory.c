// refused: FILLS_LIBC_was_not_said_of_names
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

static void names(const char **out) { *out = "a literal"; }
void f(void) { OWN_LIBC(const char, name); names(libc_out(name, names)); }
