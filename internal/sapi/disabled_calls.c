// The functions that php.ini disables and Cairo's own PHP code calls. See
// disabled_calls.h.

#include <string.h>

#include <php.h>
#include <SAPI.h>

#include "disabled_calls.h"
#include "_cgo_export.h"
#include "own.h"

// At the module's startup PHP has read php.ini and has not yet taken the
// listed functions away, which it does before any PHP code runs: what is
// said here comes before the line of the runtime that fails for it. The
// setting is read as PHP read it (a php.ini, cairo.yml, the command line),
// and it is the system's alone, so no later value counts. `cairo php` is
// PHP's command line, which says nothing of a php.ini.
static void disabled_startup(void)
{
	char *list = NULL;
	if (strcmp(sapi_module.name, "cli") == 0) {
		return;
	}
	if (cfg_get_string("disable_functions", &list) == FAILURE || list == NULL || *list == '\0') {
		return;
	}
	goDisabledFunctions(list);
}

const cairo_extension cairo_disabled_calls = {.startup = disabled_startup};
