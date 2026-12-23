// A module whose startup stops the build that is proving the binary it is
// in (the process that leftover.sh noted in BUILD_FILE): see config.m4.
#ifdef HAVE_CONFIG_H
#include "config.h"
#endif
#include <signal.h>
#include <stdio.h>

#include "php.h"

#define BUILD_FILE "/tmp/cairo-leftover-build"

static PHP_MINIT_FUNCTION(leftover)
{
	FILE *f = fopen(BUILD_FILE, "r");
	int pid;
	if (f != NULL) {
		if (fscanf(f, "%d", &pid) == 1 && pid > 1) {
			kill(pid, SIGSTOP);
		}
		fclose(f);
	}
	return SUCCESS;
}

zend_module_entry leftover_module_entry = {
	STANDARD_MODULE_HEADER,
	"leftover",
	NULL,
	PHP_MINIT(leftover),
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
