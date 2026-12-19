#ifndef CAIRO_EXTRA_MODULES_H
#define CAIRO_EXTRA_MODULES_H

// Has PHP register the extensions that the builder compiled into the binary
// (extra_modules.c) right after its own built-in ones. Before
// php_module_startup(); a binary without any is left as it is.
void cairo_extra_modules_hook(void);

#endif
