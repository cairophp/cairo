// The "last error" of a call, moved with a fiber that is made to give way:
// see last_errors.h.

#include "last_errors.h"

static void clear(void)
{
	if (PG(last_error_message) != NULL) {
		zend_string_release(PG(last_error_message));
		PG(last_error_message) = NULL;
	}
	if (PG(last_error_file) != NULL) {
		zend_string_release(PG(last_error_file));
		PG(last_error_file) = NULL;
	}
	PG(last_error_type) = 0;
	PG(last_error_lineno) = 0;
}

void cairo_last_errors_take(cairo_last_errors *into)
{
	into->type = PG(last_error_type);
	into->lineno = (uint32_t)PG(last_error_lineno);
	into->message = PG(last_error_message);
	into->file = PG(last_error_file);
	PG(last_error_message) = NULL;
	PG(last_error_file) = NULL;
	clear();
#if PHP_VERSION_ID >= 80600
	into->json = JSON_G(error_details);
	php_json_error_details_clear(&JSON_G(error_details));
#else
	into->json = JSON_G(error_code);
	JSON_G(error_code) = PHP_JSON_ERROR_NONE;
#endif
	into->pcre = PCRE_G(error_code);
	PCRE_G(error_code) = PHP_PCRE_NO_ERROR;
}

void cairo_last_errors_give(cairo_last_errors *from)
{
	clear();
	PG(last_error_type) = from->type;
	PG(last_error_lineno) = from->lineno;
	PG(last_error_message) = from->message;
	PG(last_error_file) = from->file;
#if PHP_VERSION_ID >= 80600
	JSON_G(error_details) = from->json;
#else
	JSON_G(error_code) = from->json;
#endif
	PCRE_G(error_code) = from->pcre;
}
