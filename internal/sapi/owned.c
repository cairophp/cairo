// The PHP request as the owner of what Go keeps open for its objects.

#include <php.h>

#include "owned.h"
#include "_cgo_export.h"
#include "own.h"

// This PHP request's number at Go, 0 before it opened anything.
static __thread uint64_t owner;

// cairo_owner(): int
// The number that an operation which opens something is given ('owner').
PHP_FUNCTION(cairo_owner)
{
	ZEND_PARSE_PARAMETERS_NONE();
	if (owner == 0) {
		owner = goOwnerBegin();
	}
	RETURN_LONG((zend_long)owner);
}

static void owned_request_end(void)
{
	if (owner != 0) {
		goOwnerEnd(owner);
		owner = 0;
	}
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_cairo_owner, 0, 0, IS_LONG, 0)
ZEND_END_ARG_INFO()

static const zend_function_entry owned_functions[] = {
	PHP_FE(cairo_owner, arginfo_cairo_owner)
	PHP_FE_END
};

const cairo_extension cairo_owned = {.request_end = owned_request_end, .functions = owned_functions};
