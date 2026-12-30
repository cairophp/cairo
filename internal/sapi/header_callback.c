// See header_callback.h.
#include <php.h>
#include <SAPI.h>

#include "header_callback.h"
#include "own.h"

#if PHP_VERSION_ID >= 80600
#define SET_NOW SG(send_header_fcc)
#else
#define SET_NOW SG(callback_func)
#endif

void cairo_header_callback_begin(cairo_header_callback *callback)
{
	*callback = (cairo_header_callback){0};
}

void cairo_header_callback_exchange(cairo_header_callback *callback)
{
	cairo_header_callback was = SET_NOW;
	SET_NOW = *callback;
	*callback = was;
}

static bool is_set(const cairo_header_callback *callback)
{
#if PHP_VERSION_ID >= 80600
	return ZEND_FCC_INITIALIZED(*callback);
#else
	return Z_TYPE_P(callback) != IS_UNDEF;
#endif
}

void cairo_header_callback_drop(cairo_header_callback *callback)
{
#if PHP_VERSION_ID >= 80600
	if (is_set(callback)) {
		cairo_header_callback was = *callback;
		cairo_header_callback_begin(callback);
		zend_fcc_dtor(&was);
	}
#else
	val_drop(callback);
#endif
}

bool cairo_header_callback_is_set(void)
{
	return is_set(&SET_NOW);
}

void cairo_header_callback_forget(void)
{
	if (cairo_header_callback_is_set()) {
		cairo_header_callback left;
		cairo_header_callback_begin(&left);
		cairo_header_callback_exchange(&left);
		cairo_header_callback_drop(&left);
	}
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_call_header_callback, 0, 0, 0)
ZEND_END_ARG_INFO()

// cairo_call_header_callback(): void. The page's headers are read next: what
// the code registered for that moment runs, once.
static PHP_FUNCTION(cairo_call_header_callback)
{
	ZEND_PARSE_PARAMETERS_NONE();
	if (!cairo_header_callback_is_set()) {
		return;
	}
	cairo_header_callback callback;
	cairo_header_callback_begin(&callback);
	cairo_header_callback_exchange(&callback);
	OWN_VAL(result);
#if PHP_VERSION_ID >= 80600
	zend_call_known_fcc(&callback, val_out(&result), 0, NULL, NULL);
#else
	SG(fci_cache) = empty_fcall_info_cache;
	call_user_function(NULL, NULL, &callback, val_out(&result), 0, NULL);
#endif
	cairo_header_callback_drop(&callback);
}

static const zend_function_entry functions[] = {
	PHP_FE(cairo_call_header_callback, arginfo_cairo_call_header_callback)
	PHP_FE_END
};

const cairo_extension cairo_header_callbacks = {.functions = functions};
