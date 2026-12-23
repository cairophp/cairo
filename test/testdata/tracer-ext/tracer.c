// A PHP extension that does what a tracer, a profiler or a debugger does
// at its start: it asks PHP for reserved pointers (four, with the one that
// opcache has and the one that Cairo has that is all six) and keeps
// something of its own for each fiber in one of them.
// reserved_pointers_test.go builds it and loads it into the server it tests.

#include <php.h>
#include <zend_extensions.h>
#include <zend_fibers.h>
#include <zend_observer.h>

#define TRACER_HANDLES 4

static int handles[TRACER_HANDLES];

// How often the fiber was switched to, counted in its reserved pointer.
static void tracer_switch(zend_fiber_context *from, zend_fiber_context *to)
{
	(void)from;
	if (handles[0] >= 0) {
		to->reserved[handles[0]] = (void *)((uintptr_t)to->reserved[handles[0]] + 1);
	}
}

// tracer_handles(): list<int>
// The reserved pointers PHP gave the extension: an index each, -1 for one
// it had none left for.
PHP_FUNCTION(tracer_handles)
{
	ZEND_PARSE_PARAMETERS_NONE();
	array_init(return_value);
	for (int i = 0; i < TRACER_HANDLES; i++) {
		add_next_index_long(return_value, handles[i]);
	}
}

// tracer_switches(): int
// How often the running fiber was switched to; -1 without a pointer to
// count in.
PHP_FUNCTION(tracer_switches)
{
	ZEND_PARSE_PARAMETERS_NONE();
	if (handles[0] < 0 || EG(current_fiber_context) == NULL) {
		RETURN_LONG(-1);
	}
	RETURN_LONG((zend_long)(uintptr_t)EG(current_fiber_context)->reserved[handles[0]]);
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_tracer_handles, 0, 0, IS_ARRAY, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_tracer_switches, 0, 0, IS_LONG, 0)
ZEND_END_ARG_INFO()

static PHP_MINIT_FUNCTION(tracer)
{
	for (int i = 0; i < TRACER_HANDLES; i++) {
		handles[i] = zend_get_resource_handle("tracer");
	}
	zend_observer_fiber_switch_register(tracer_switch);
	return SUCCESS;
}

static const zend_function_entry tracer_functions[] = {
	PHP_FE(tracer_handles, arginfo_tracer_handles)
	PHP_FE(tracer_switches, arginfo_tracer_switches)
	PHP_FE_END
};

zend_module_entry tracer_module_entry = {
	STANDARD_MODULE_HEADER,
	"tracer",
	tracer_functions,
	PHP_MINIT(tracer), NULL, NULL, NULL, NULL,
	"1",
	STANDARD_MODULE_PROPERTIES
};

ZEND_GET_MODULE(tracer)
