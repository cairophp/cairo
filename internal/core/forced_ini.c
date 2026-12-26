#include <stdlib.h>
#include <string.h>

#include <php.h>

#include "forced_ini.h"
#include "own.h"

// Settings no php.ini may change: each worker thread is one PHP request that
// lasts as long as the server, so PHP's own time limits would end it. Request
// deadlines are Cairo's (Middleware::timeout()). opcache's huge code pages
// would remap the binary's code, Go's runtime with it, while Go's threads
// run: Cairo moves its code itself (hugecode.c, --huge-pages).
//
// The first line keeps what php.ini asked for as its time limit, under a
// name of its own, for whoever gives it to requests (cfg_get_long()): PHP
// puts a setting's value where an ini line names it as ${name}, so no file
// is read for it later. cairo.c gives the setting an empty default, or PHP
// would look for a name that no php.ini has set in the environment.
static const char cairo_forced_ini[] =
	"cairo.max_execution_time=${max_execution_time}\n"
	"max_execution_time=0\n"
	"max_input_time=-1\n"
	"opcache.huge_code_pages=0\n";

char *cairo_forced_entries(const char *ini)
{
	size_t n = strlen(ini), m = sizeof(cairo_forced_ini);
	OWN_LIBC_MEM(char, entries);
	if (libc_mem_new(entries, n + m)) {
		libc_mem_write(entries, 0, ini, n);
		libc_mem_write(entries, n, cairo_forced_ini, m);
	}
	return libc_mem_give(entries);   // the SAPI module's ini_entries, for the life of the process
}
