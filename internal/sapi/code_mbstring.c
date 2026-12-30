// See code_mbstring.h. PHP has this once for the thread, begins it with a PHP
// request and ends it with one, which here is the thread's whole life. So a
// script's is begun and ended by mbstring's own functions for that, with the
// script's in place.
#include <php.h>

#include "code_mbstring.h"
#include "own.h"

#ifdef HAVE_MBSTRING

static const zend_module_entry *module;              // set at module startup
static __thread zend_mbstring_globals *mb;           // PHP's, for the thread's life
REQUEST_STRUCTS(cairo_code_mbstring, own, 1);        // the thread's, while a script's is in place

// The struct for mb_ereg() is PHP's private one, which mbstring makes and
// frees with its globals. While neither a script's nor the thread's is in
// place, a spare one is: the handler of an ini setting writes through it.
static __thread void *spare;
REQUEST_FLAG(a_scripts);                             // is in place

static void *regex_new(void)
{
	zend_mbstring_globals fresh;
	module->globals_ctor(&fresh);
#ifdef HAVE_MBREGEX
	return fresh.mb_regex_globals;
#else
	return NULL;
#endif
}

static void regex_free(void *regex)
{
#ifdef HAVE_MBREGEX
	zend_mbstring_globals only = {0};
	only.mb_regex_globals = regex;
	module->globals_dtor(&only);
#endif
}

static void *regex_in_place(void)
{
#ifdef HAVE_MBREGEX
	return mb->mb_regex_globals;
#else
	return NULL;
#endif
}

static void regex_put(void *regex)
{
#ifdef HAVE_MBREGEX
	mb->mb_regex_globals = regex;
#endif
}

void cairo_code_mbstring_startup(void)
{
	const zend_module_entry *m = zend_hash_str_find_ptr(&module_registry, "mbstring", sizeof("mbstring") - 1);
	if (m != NULL && m->globals_size == sizeof(zend_mbstring_globals) && m->globals_ctor != NULL) {
		module = m;
	}
}

void cairo_code_mbstring_out(cairo_code_mbstring *m)
{
	if (mb == NULL) {
		return;
	}
	if (m == NULL) {
		m = &own[0];
	}
#define OUT(type, field) m->field = mb->field;
	CAIRO_MBSTRING_FIELDS(OUT)
#undef OUT
	m->regex = regex_in_place() == spare ? NULL : regex_in_place();
	mb->current_detect_order_list = NULL;
	mb->current_detect_order_list_size = 0;
	mb->all_encodings_list = NULL;
	mb->last_used_encoding_name = NULL;
	mb->last_used_encoding = NULL;
	regex_put(spare);
}

void cairo_code_mbstring_in(const cairo_code_mbstring *m)
{
	if (mb == NULL) {
		return;
	}
	if (m == NULL) {
		m = &own[0];
	}
	mem_drop(mb->current_detect_order_list);   // the handler of mbstring.detect_order makes one
#define IN(type, field) mb->field = m->field;
	CAIRO_MBSTRING_FIELDS(IN)
#undef IN
	regex_put(m->regex == NULL ? spare : m->regex);
	a_scripts = m != &own[0];
}

// Answers with what a function of mb_ereg()'s answers, or sets it. PHP 8.6
// deprecates them, which is the app's to hear when its own code calls one:
// the copy that is called here says nothing.
static void regex_call(const char *name, zval *result, zval *given)
{
	const zend_function *f = zend_hash_str_find_ptr(EG(function_table), name, strlen(name));
	if (f != NULL && f->type == ZEND_INTERNAL_FUNCTION && EG(exception) == NULL) {
		zend_function quiet = {.internal_function = f->internal_function};
		quiet.common.fn_flags &= ~ZEND_ACC_DEPRECATED;
		zend_call_known_function(&quiet, NULL, NULL, result, given != NULL ? 1 : 0, given, NULL);
	}
}

// A script starts with what the thread has set, as with its other settings.
static void start(zval *encoding, zval *options)
{
	regex_put(regex_new());
	module->request_startup_func(module->type, module->module_number);
	mem_drop(mb->current_detect_order_list);
	size_t size = own[0].current_detect_order_list_size;
	if (size > 0) {
		OWN_MEM(const mbfl_encoding *, order);
		mem_new(order, size);
		mem_write(order, 0, own[0].current_detect_order_list, size);
		mb->current_detect_order_list = mem_give(order);
	}
	mb->current_detect_order_list_size = size;
#define SAME(field) mb->field = own[0].field;
	SAME(current_internal_encoding) SAME(internal_encoding_set)
	SAME(current_http_output_encoding) SAME(http_output_set)
	SAME(http_input_set)
	SAME(current_filter_illegal_mode) SAME(current_filter_illegal_substchar)
#undef SAME
	OWN_VAL(result);
	if (Z_TYPE_P(encoding) == IS_STRING) {
		regex_call("mb_regex_encoding", val_of(&result), encoding);
	}
	if (Z_TYPE_P(options) == IS_STRING) {
		val_drop(&result);
		regex_call("mb_regex_set_options", val_of(&result), options);
	}
}

void cairo_code_mbstring_begin(cairo_code_mbstring *m)
{
	if (module == NULL) {
		return;
	}
	if (mb == NULL) {
		mb = TSRMG_BULK(*module->globals_id_ptr, zend_mbstring_globals *);
	}
	if (spare == NULL) {
		spare = regex_new();
	}
	OWN_VAL(encoding);
	OWN_VAL(options);
	regex_call("mb_regex_encoding", val_of(&encoding), NULL);
	regex_call("mb_regex_set_options", val_of(&options), NULL);
	bool failed = false;
	cairo_code_mbstring_out(NULL);
	zend_try {
		start(val_of(&encoding), val_of(&options));
	} zend_catch {   // no memory: the thread has its own back before the error goes on
		failed = true;
	} zend_end_try();
	cairo_code_mbstring_out(m);
	cairo_code_mbstring_in(NULL);
	if (failed) {
		cairo_code_mbstring_cut(m);
		zend_bailout();
	}
}

void cairo_code_mbstring_end(void)
{
	if (mb == NULL || !a_scripts) {
		return;
	}
	module->request_shutdown_func(module->type, module->module_number);
	regex_free(regex_in_place());
	regex_put(spare);
	a_scripts = false;
}

void cairo_code_mbstring_cut(const cairo_code_mbstring *m)
{
	if (mb == NULL || m->regex == NULL) {
		return;
	}
	cairo_code_mbstring_out(NULL);
	cairo_code_mbstring_in(m);
	cairo_code_mbstring_end();
	cairo_code_mbstring_in(NULL);
}

void cairo_code_mbstring_shutdown(void)
{
	if (spare != NULL) {
		regex_free(spare);
		spare = NULL;
	}
}

#else

void cairo_code_mbstring_startup(void) {}
void cairo_code_mbstring_begin(cairo_code_mbstring *m) {}
void cairo_code_mbstring_out(cairo_code_mbstring *m) {}
void cairo_code_mbstring_in(const cairo_code_mbstring *m) {}
void cairo_code_mbstring_end(void) {}
void cairo_code_mbstring_cut(const cairo_code_mbstring *m) {}
void cairo_code_mbstring_shutdown(void) {}

#endif
