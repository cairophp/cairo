// The "last error" of a call, moved with a fiber that is made to give way:
// see last_errors.h.

#include "last_errors.h"

// The start of libxml's and openssl's globals, the same from PHP 8.3 to 8.6.
// Their headers are not among those a static PHP installs, and libxml's
// needs libxml2's own.
typedef struct {
	zval stream_context;
	smart_str error_buffer;
	zend_llist *error_list;
} libxml_errors;

typedef struct {
	void *errors;
	void *errors_mark;
} openssl_errors;

// The globals of the extension name on this thread, at least size bytes,
// or NULL where PHP was built without it. libxml's are static to its file:
// the module registry names them for every extension.
static void *globals_of(const char *name, size_t size)
{
	zend_module_entry *m = zend_hash_str_find_ptr(&module_registry, name, strlen(name));
	if (m == NULL || m->globals_size < size || m->globals_id_ptr == NULL) {
		return NULL;
	}
	return TSRMG_BULK(*m->globals_id_ptr, void *);
}

static void take_xml(cairo_last_errors *into)
{
	libxml_errors *g = globals_of("libxml", sizeof(libxml_errors));
	into->xml = g != NULL && g->error_list != NULL;
	if (g == NULL) {
		return;
	}
	into->xml_message = g->error_buffer;
	memset(&g->error_buffer, 0, sizeof(g->error_buffer));
	if (into->xml) {
		into->xml_errors = *g->error_list;
		zend_llist_init(g->error_list, into->xml_errors.size, into->xml_errors.dtor, into->xml_errors.persistent);
	}
}

static void give_xml(cairo_last_errors *from)
{
	libxml_errors *g = globals_of("libxml", sizeof(libxml_errors));
	if (g == NULL) {
		return;
	}
	smart_str_free(&g->error_buffer);
	g->error_buffer = from->xml_message;
	if (!from->xml) {
		return;
	}
	if (g->error_list == NULL) {   // turned off meanwhile: the errors go with the list
		zend_llist_destroy(&from->xml_errors);
		return;
	}
	zend_llist_destroy(g->error_list);
	*g->error_list = from->xml_errors;
}

static void take_ssl(cairo_last_errors *into)
{
	openssl_errors *g = globals_of("openssl", sizeof(openssl_errors));
	into->ssl = g != NULL ? g->errors : NULL;
	into->ssl_mark = g != NULL ? g->errors_mark : NULL;
	if (g != NULL) {
		g->errors = NULL;
		g->errors_mark = NULL;
	}
}

static void give_ssl(cairo_last_errors *from)
{
	openssl_errors *g = globals_of("openssl", sizeof(openssl_errors));
	if (g == NULL) {
		return;
	}
	if (g->errors != NULL) {
		pefree(g->errors, 1);
	}
	if (g->errors_mark != NULL) {
		pefree(g->errors_mark, 1);
	}
	g->errors = from->ssl;
	g->errors_mark = from->ssl_mark;
}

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
	take_xml(into);
	take_ssl(into);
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
	give_xml(from);
	give_ssl(from);
}
