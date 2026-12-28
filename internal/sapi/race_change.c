// What looks like a change of a property and is none, for the race detector
// (race.c). Its handlers run before PHP's, so they have to know what PHP is
// about to do: an assignment that throws and an end() that takes the array by
// reference leave the value as it was, and a change that did not happen makes
// a race of code that has none.

#include <php.h>

#include "race_change.h"
#include "own.h"

// ---- an assignment that throws ----------------------------------------------

// Whether PHP makes a value of the property's type of the scalar v, where the
// code has no strict types.
static bool converts(uint32_t types, const zval *v)
{
	if ((types & MAY_BE_STRING) || (types & MAY_BE_BOOL) == MAY_BE_BOOL) {
		return true;
	}
	if (Z_TYPE_P(v) == IS_STRING) {
		return (types & (MAY_BE_LONG | MAY_BE_DOUBLE))
			&& is_numeric_string_ex(Z_STRVAL_P(v), Z_STRLEN_P(v), NULL, NULL, true, NULL, NULL) != 0;
	}
	return (types & MAY_BE_DOUBLE)
		|| ((types & MAY_BE_LONG) && (Z_TYPE_P(v) != IS_DOUBLE || ZEND_DOUBLE_FITS_LONG(Z_DVAL_P(v))));
}

// Whether an object of class ce is one of the classes of the type. No class is
// loaded: one that is not there has no objects.
static bool names(const zend_property_info *info, const zend_class_entry *ce)
{
	zend_type type = info->type;   // a copy: PHP before 8.5 walks no const type
	const zend_type *one;
	ZEND_TYPE_FOREACH(type, one) {
		if (!ZEND_TYPE_HAS_NAME(*one)) {
			return true;   // several classes at once (A&B): not looked into
		}
		zend_string *name = ZEND_TYPE_NAME(*one);
		const zend_class_entry *wanted;
		if (zend_string_equals_literal_ci(name, "self")) {
			wanted = info->ce;
		} else if (zend_string_equals_literal_ci(name, "parent")) {
			wanted = info->ce->parent;
		} else {
			wanted = zend_lookup_class_ex(name, NULL, ZEND_FETCH_CLASS_NO_AUTOLOAD);
		}
		if (wanted != NULL && instanceof_function(ce, wanted)) {
			return true;
		}
	} ZEND_TYPE_FOREACH_END();
	return false;
}

bool cairo_race_refused(const zend_execute_data *execute_data, const zend_property_info *info, const zval *v)
{
	ZVAL_DEREF(v);
	uint8_t type = Z_TYPE_P(v) == IS_UNDEF ? IS_NULL : Z_TYPE_P(v);
	if (!ZEND_TYPE_IS_SET(info->type) || ZEND_TYPE_CONTAINS_CODE(info->type, type)) {
		return false;
	}
	uint32_t types = ZEND_TYPE_PURE_MASK(info->type);
	bool strict = EX_USES_STRICT_TYPES();
	switch (type) {
		case IS_FALSE: case IS_TRUE: case IS_LONG: case IS_DOUBLE: case IS_STRING:
			return strict ? type != IS_LONG || !(types & MAY_BE_DOUBLE) : !converts(types, v);
		case IS_OBJECT:
			if (!strict && (types & MAY_BE_STRING) && Z_OBJCE_P(v)->__tostring != NULL) {
				return false;
			}
			return !ZEND_TYPE_IS_COMPLEX(info->type) || !names(info, Z_OBJCE_P(v));
		default:
			return true;
	}
}

// ---- a function that moves the position of an array -------------------------

static zif_handler movers[4];   // set at module startup

void cairo_race_change_startup(void)
{
	static const char *const functions[] = {"end", "reset", "next", "prev"};
	for (size_t i = 0; i < sizeof(movers) / sizeof(movers[0]); i++) {
		const zend_function *found = zend_hash_str_find_ptr(CG(function_table), functions[i], strlen(functions[i]));
		movers[i] = found != NULL && found->type == ZEND_INTERNAL_FUNCTION ? found->internal_function.handler : NULL;
	}
}

bool cairo_race_only_moves(const zend_execute_data *ex)
{
	const zend_op *op = ex->opline, *sent = op + 1;
	if ((sent->opcode != ZEND_SEND_REF && sent->opcode != ZEND_SEND_FUNC_ARG)
		|| sent->op1_type != op->result_type || sent->op1.var != op->result.var
		|| ex->call == NULL || ex->call->func->type != ZEND_INTERNAL_FUNCTION) {
		return false;
	}
	zif_handler called = ex->call->func->internal_function.handler;
	for (size_t i = 0; i < sizeof(movers) / sizeof(movers[0]); i++) {
		if (movers[i] != NULL && movers[i] == called) {
			return true;
		}
	}
	return false;
}
