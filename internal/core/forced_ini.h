#ifndef CAIRO_FORCED_INI_H
#define CAIRO_FORCED_INI_H

// The INI entries of the server: ini (a cairo.yml's ini settings), then the
// settings that no php.ini may change, which come last so that no setting
// changes them. PHP reads the entries for as long as it runs: they are
// never freed. NULL when the memory is not there.
char *cairo_forced_entries(const char *ini);

#endif
