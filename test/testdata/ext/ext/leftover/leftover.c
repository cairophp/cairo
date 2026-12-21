// A module with nothing in it, for its configure (config.m4).
#ifdef HAVE_CONFIG_H
#include "config.h"
#endif
#include "php.h"

zend_module_entry leftover_module_entry = {
	STANDARD_MODULE_HEADER,
	"leftover",
	NULL,
	NULL,
	NULL,
	NULL,
	NULL,
	NULL,
	PHP_VERSION,
	STANDARD_MODULE_PROPERTIES,
};

#ifdef COMPILE_DL_LEFTOVER
ZEND_GET_MODULE(leftover)
#endif
