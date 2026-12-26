// The extensions that the builder compiled into the binary.
//
// A static binary cannot load an extension (musl's static programs have no
// dlopen()), so the builder (cairo-build --extensions) compiles an app's
// extensions as PHP compiles its own built-in ones and links them in, with
// an object of its own that defines cairo_extra_modules: their module
// entries, and NULL at the end. A release binary has no such object, and
// the weak reference is then NULL. The core names no extension: the list is
// all it knows of them.
//
// PHP registers its built-in extensions through a function pointer as it
// starts (php_module_startup()), which is there for an embedding program to
// add its own: the extra ones are registered right after PHP's, so to PHP
// they are built in as well. A name PHP has already is refused there, which
// stops the start, and Zend starts the modules in the order of their
// declared dependencies.

#include <php.h>
#include <php_main.h>

#include "extra_modules.h"
#include "own.h"

extern zend_module_entry *const cairo_extra_modules[] __attribute__((weak));

// PHP's own function, which the hook calls first.
static int (*builtin_modules)(void);

static int with_extra_modules(void)
{
	if (builtin_modules() == FAILURE) {
		return FAILURE;
	}
	int count = 0;
	while (cairo_extra_modules[count] != NULL) {
		count++;
	}
	return php_register_extensions(cairo_extra_modules, count);
}

void cairo_extra_modules_hook(void)
{
	// Once: the server and `cairo php` each start PHP once in a process.
	if (cairo_extra_modules == NULL || builtin_modules != NULL) {
		return;
	}
	builtin_modules = php_register_internal_extensions_func;
	php_register_internal_extensions_func = with_extra_modules;
}
