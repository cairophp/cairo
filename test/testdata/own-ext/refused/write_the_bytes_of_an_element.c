// refused: array type | flexible array member
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

typedef struct { int kind; char text[]; } note;
void f(void) { OWN_LIBC_TAILED(note, m); if (libc_tailed_new(m, 4)) { libc_tailed_set(m, text, "abc"); } }
