#ifndef CAIRO_CODE_LOADERS_H
#define CAIRO_CODE_LOADERS_H

#include <php.h>

// The class loaders of each script (spl_autoload_register()), where scripts
// run side by side: PHP has one list for the thread, which nothing outside
// its own file can reach, so a script's are in a list of its own that is
// asked after the thread's.

// Exchanges the running code's list with another. A script's is an array;
// what is none is the thread's own code, whose loaders are in PHP's list.
void cairo_code_loaders_exchange(zval *list);

void cairo_code_loaders_startup(void);

#endif
