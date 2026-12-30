// See code_closures.h.
//
// From PHP 8.6 on a closure that takes nothing with it is made once and kept:
// the function that makes it has it in its cache, and PHP a reference in a
// list of the PHP request's. In fiber mode that request is the thread's life,
// so the closures of every script would stay, and one that is found by its
// function's address could be found for the next function at that address. So
// each script has lists of its own, which go before its functions do.
//
// The caches of Cairo's own functions are one for the thread (code_tables.c),
// and what they keep while a script runs is in the script's lists. Those
// closures, which are all of Cairo's functions or of PHP's, go to the thread's
// lists as the script ends.
#include <php.h>
#include <zend_closures.h>
#include <zend_stack.h>

#include "code_closures.h"
#include "code_tables.h"
#include "own.h"

#if PHP_VERSION_ID < 80600

void cairo_code_closures_exchange(cairo_code_closures *c) { (void)c; }
void cairo_code_closures_begin(cairo_code_closures *c) { (void)c; }
void cairo_code_closures_end(cairo_code_closures *c) { (void)c; }
void cairo_code_closures_forget(void) {}

#else

#define EXCHANGE(type, a, b) do { type was = (a); (a) = (b); (b) = was; } while (0)

void cairo_code_closures_exchange(cairo_code_closures *c)
{
	EXCHANGE(HashTable, EG(callable_convert_cache), c->converted);
	EXCHANGE(HashTable, EG(partial_function_application_cache), c->partial);
	EXCHANGE(zend_stack, EG(lambda_cache), c->lambdas);
}

// Whether the closure is of a function of Cairo's or of PHP's own.
static bool is_the_threads(zend_object *closure)
{
	const zend_function *function = zend_get_closure_method_def(closure);
	return function->type == ZEND_INTERNAL_FUNCTION || cairo_is_own_file(function->op_array.filename);
}

void cairo_code_closures_begin(cairo_code_closures *c)
{
	HashTable *has = &EG(callable_convert_cache);
	zend_hash_init(&c->converted, 8, NULL, ZVAL_PTR_DTOR, 0);
	zend_hash_init(&c->partial, 8, NULL, EG(partial_function_application_cache).pDestructor, 0);
	zend_stack_init(&c->lambdas, sizeof(zend_object *));
	for (uint32_t i = 0; i < has->nNumUsed; i++) {
		Bucket *one = &has->arData[i];
		if (Z_TYPE(one->val) == IS_OBJECT && is_the_threads(Z_OBJ(one->val))) {
			val_share(zend_hash_index_lookup(&c->converted, one->h), &one->val);
		}
	}
}

static void let_go(void *place)
{
	obj_drop((zend_object **)place);
}

// Takes the closures of Cairo's functions out of the list, for the thread's or
// for nobody (to is NULL).
static void take_own(zend_stack *from, zend_stack *to)
{
	zend_object **all = zend_stack_base(from);
	int left = 0;
	for (int i = 0; i < zend_stack_count(from); i++) {
		if (!is_the_threads(all[i])) {
			all[left++] = all[i];
		} else if (to != NULL) {
			zend_stack_push(to, &all[i]);
		} else {
			obj_drop(&all[i]);
		}
	}
	from->top = left;
}

void cairo_code_closures_end(cairo_code_closures *c)
{
	HashTable *converted = &EG(callable_convert_cache);
	for (uint32_t i = 0; i < converted->nNumUsed; i++) {
		Bucket *one = &converted->arData[i];
		if (Z_TYPE(one->val) != IS_OBJECT || !is_the_threads(Z_OBJ(one->val))) {
			continue;
		}
		zval *place = zend_hash_index_lookup(&c->converted, one->h);
		if (Z_TYPE_P(place) == IS_NULL) {
			val_move(place, &one->val);
		} else if (Z_OBJ_P(place) != Z_OBJ(one->val)) {   // two scripts made it side by side
			zend_object *second = NULL;
			obj_share(&second, Z_OBJ(one->val));
			zend_stack_push(&c->lambdas, &second);   // the list's from here on
		}
	}
	table_end(converted);
	table_end(&EG(partial_function_application_cache));
	take_own(&EG(lambda_cache), &c->lambdas);
	zend_stack_clean(&EG(lambda_cache), let_go, true);
}

void cairo_code_closures_forget(void)
{
	take_own(&EG(lambda_cache), NULL);
}

#endif
