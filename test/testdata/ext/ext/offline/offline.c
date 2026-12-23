// A module with nothing in it, for its configure (config.m4).
#ifdef HAVE_CONFIG_H
#include "config.h"
#endif
#include "php.h"

zend_module_entry offline_module_entry = {
	STANDARD_MODULE_HEADER,
	"offline",
	NULL,
	NULL,
	NULL,
	NULL,
	NULL,
	NULL,
	PHP_VERSION,
	STANDARD_MODULE_PROPERTIES,
};

#ifdef COMPILE_DL_OFFLINE
ZEND_GET_MODULE(offline)
#endif
