// refused: poisoned
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

typedef struct { int kind; char text[]; } note;
void f(void) { OWN_LIBC_TAILED(note, m); if (libc_tailed_new(m, 4)) { m.own_ct_->text[0] = 1; } }
