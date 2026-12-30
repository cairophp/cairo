// refused: no zend_list_delete() here, a resource is dropped by its place: res_drop()
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(zend_resource *r) { zend_list_delete(r); }
