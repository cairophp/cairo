// What the SAPI in cairo.c shares with the command line in cli.c.
#ifndef CAIRO_MODULE_H
#define CAIRO_MODULE_H

#include <php.h>

// The cairo module: Cairo's PHP functions and the startup of the extensions.
extern zend_module_entry cairo_module_entry;

// The calling thread is PHP thread tid from now on (cairo_thread_id()): the
// thread of the command line, which cairo_thread_run() did not start.
void cairo_thread_adopt(int tid);

// The calling thread's PHP is about to shut down: no other thread
// interrupts it from now on (cairo_vm_interrupt()).
void cairo_thread_leave(void);

// Puts the defaults that both SAPIs share into configuration_hash, below
// what a php.ini sets.
void cairo_shared_ini_defaults(HashTable *configuration_hash);

// cairo_cli_script(): void and cairo_cli_script_stack(bool $on): void, in
// cli.c, for the module's function table.
PHP_FUNCTION(cairo_cli_script);
PHP_FUNCTION(cairo_cli_script_stack);

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_cli_script_stack, 0, 0, 1)
	ZEND_ARG_INFO(0, on)
ZEND_END_ARG_INFO()

#endif
