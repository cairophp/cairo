// A PHP extension for the tests: a class whose table of handlers is written
// again for every object it makes, as phpredis writes its own (a copy of
// PHP's table, then the offset and the free handler). The table is the
// process's, so between the two steps another thread reads PHP's free
// handler and no offset there.

// Before the system's headers: PHP's own use memrchr().
#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <stdatomic.h>
#include <unistd.h>

#include <php.h>

typedef struct {
	zend_long made_by;   // what the offset is for
	zend_object *beside; // of a class that extends this one: an object of this one, made with it
	zend_object std;
} rewritten;

static zend_class_entry *rewritten_ce;
static zend_object_handlers rewritten_handlers;
static atomic_long made, freed;

static void rewritten_free(zend_object *obj)
{
	rewritten *r = (rewritten *)((char *)obj - offsetof(rewritten, std));
	if (r->beside != NULL) {
		OBJ_RELEASE(r->beside);
	}
	atomic_fetch_add(&freed, 1);
	zend_object_std_dtor(obj);
}

static zend_object *rewritten_new(zend_class_entry *ce)
{
	rewritten *r = zend_object_alloc(sizeof(*r), ce);
	zend_object_std_init(&r->std, ce);
	object_properties_init(&r->std, ce);
	memcpy(&rewritten_handlers, &std_object_handlers, sizeof(rewritten_handlers));
	usleep(50);   // the two steps apart, so that a test meets what a server meets in a day
	rewritten_handlers.offset = offsetof(rewritten, std);
	rewritten_handlers.free_obj = rewritten_free;
	r->std.handlers = &rewritten_handlers;
	atomic_fetch_add(&made, 1);
	// A create_object that makes another object of its class on the way.
	zval beside;
	if (ce != rewritten_ce && object_init_ex(&beside, rewritten_ce) == SUCCESS) {
		r->beside = Z_OBJ(beside);
	}
	return &r->std;
}

// An extension that finds no memory for the first object of the process.
static zend_object *failing_new(zend_class_entry *ce)
{
	static atomic_bool failed;
	if (!atomic_exchange(&failed, true)) {
		zend_error_noreturn(E_ERROR, "no memory for this object, says a test");
	}
	return rewritten_new(ce);
}

// handlers_counts(): array{made: int, freed: int}, of the process.
PHP_FUNCTION(handlers_counts)
{
	ZEND_PARSE_PARAMETERS_NONE();
	array_init(return_value);
	add_assoc_long(return_value, "made", atomic_load(&made));
	add_assoc_long(return_value, "freed", atomic_load(&freed));
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_handlers_counts, 0, 0, IS_ARRAY, 0)
ZEND_END_ARG_INFO()

// HandlersRewritten::made(): int. A class of an app that extends this one
// inherits a method, as it does of a real extension's class.
PHP_METHOD(HandlersRewritten, made)
{
	ZEND_PARSE_PARAMETERS_NONE();
	RETURN_LONG(atomic_load(&made));
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_rewritten_made, 0, 0, IS_LONG, 0)
ZEND_END_ARG_INFO()

static const zend_function_entry rewritten_methods[] = {
	PHP_ME(HandlersRewritten, made, arginfo_rewritten_made, ZEND_ACC_PUBLIC)
	PHP_FE_END
};

static PHP_MINIT_FUNCTION(handlers)
{
	zend_class_entry ce;
	INIT_CLASS_ENTRY(ce, "HandlersRewritten", rewritten_methods);
	rewritten_ce = zend_register_internal_class(&ce);
	rewritten_ce->create_object = rewritten_new;
	INIT_CLASS_ENTRY(ce, "HandlersFailing", NULL);
	zend_register_internal_class(&ce)->create_object = failing_new;
	return SUCCESS;
}

static const zend_function_entry handlers_functions[] = {
	PHP_FE(handlers_counts, arginfo_handlers_counts)
	PHP_FE_END
};

zend_module_entry handlers_module_entry = {
	STANDARD_MODULE_HEADER,
	"handlers",
	handlers_functions,
	PHP_MINIT(handlers), NULL, NULL, NULL, NULL,
	"1",
	STANDARD_MODULE_PROPERTIES
};

ZEND_GET_MODULE(handlers)
