// refused: the bytes behind an element are its last member
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

typedef struct { char name[16]; int kind; char text[]; } note;
void f(void) { OWN_LIBC_TAILED(note, m); if (libc_tailed_new(m, 4)) { libc_tailed_write(m, name, 0, "abc", 3); } }
