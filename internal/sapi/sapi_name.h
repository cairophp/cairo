#ifndef CAIRO_SAPI_NAME_H
#define CAIRO_SAPI_NAME_H

// The code that runs is a script that answers a request: PHP_SAPI and
// php_sapi_name() say "cairo" from here on, also where the process is a
// program (cairo run), whose own code reads "cli". In fiber mode that is the
// script's own table of constants, elsewhere the PHP request's.
void cairo_sapi_name_of_script(void);

#endif
