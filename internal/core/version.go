package core

/*
#include <php.h>

static const char *cairo_php_version(void) { return PHP_VERSION; }
*/
import "C"

// PHPVersion is the version of the PHP that the binary is built with.
func PHPVersion() string { return C.GoString(C.cairo_php_version()) }
