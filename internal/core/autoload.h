#ifndef CAIRO_AUTOLOAD_H
#define CAIRO_AUTOLOAD_H

#include <stdbool.h>

// A class that one fiber is loading, and another one asks for. PHP remembers
// for the thread which classes are being loaded, so that an autoloader that
// asks for its own class ends, and tells everybody who asks meanwhile that
// there is no such class. Where an autoloader waits (the class's file runs
// code that does, a loader takes a lock), that was another request's code,
// which failed with "Class not found". Here only the fiber that loads it is
// told so, and any other one waits until the class is there.

// Whether the running fiber is loading a class: it does not give way in the
// middle of an autoloader.
bool cairo_autoloading(void);

// At module startup, once PHP's own autoloading is there.
void cairo_autoload_startup(void);

// As the PHP request shuts down.
void cairo_autoload_shutdown(void);

#endif
