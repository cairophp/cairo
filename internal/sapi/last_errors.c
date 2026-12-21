// The "last error" of a call, moved with a fiber that is made to give way:
// see last_errors.h.

#include <dlfcn.h>
#include <pthread.h>
#include "last_errors.h"
#include "copied_layouts.h"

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
	cairo_libxml_errors *g = globals_of("libxml", sizeof(cairo_libxml_errors));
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
	cairo_libxml_errors *g = globals_of("libxml", sizeof(cairo_libxml_errors));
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
	cairo_openssl_errors *g = globals_of("openssl", sizeof(cairo_openssl_errors));
	into->ssl = g != NULL ? g->errors : NULL;
	into->ssl_mark = g != NULL ? g->errors_mark : NULL;
	if (g != NULL) {
		g->errors = NULL;
		g->errors_mark = NULL;
	}
}

static void give_ssl(cairo_last_errors *from)
{
	cairo_openssl_errors *g = globals_of("openssl", sizeof(cairo_openssl_errors));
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

// A state that was taken and is not back yet, in the thread's list of them.
typedef struct kept {
	cairo_last_errors errors;   // first: a state's address is its entry's
	struct kept *prev, *next;
} kept;
static __thread kept *first;

// The tests' binary defines it (test/probe/main_errors.go) to have the
// next take find no memory, which no test can make happen otherwise.
extern bool cairo_last_errors_test_no_memory(void) __attribute__((weak));

// libxml2's own last error, which libxml_get_last_error() reads on PHP 8.3,
// and from 8.4 on where the app has not asked for internal errors: the
// library's, per thread, and no part of PHP's globals. The binary has
// xmlResetLastError() where libxml2 is linked in; where it came with a
// library that PHP loaded, a weak reference stays NULL and the function is
// looked up among the loaded libraries. NULL where PHP has no libxml.
extern void xmlResetLastError(void) __attribute__((weak));
static void (*xml_reset_last)(void);
static pthread_once_t xml_reset_once = PTHREAD_ONCE_INIT;

static void find_xml_reset(void)
{
	xml_reset_last = xmlResetLastError != NULL ? xmlResetLastError : (void (*)(void))dlsym(RTLD_DEFAULT, "xmlResetLastError");
}

// What a switch between requests could not take is cleared: the request
// that runs next reads none of it, and the one it was left by loses it.
static void forget(void)
{
	clear();
	pthread_once(&xml_reset_once, find_xml_reset);
	if (xml_reset_last != NULL) {
		xml_reset_last();
	}
#if PHP_VERSION_ID >= 80600
	php_json_error_details_clear(&JSON_G(error_details));
#else
	JSON_G(error_code) = PHP_JSON_ERROR_NONE;
#endif
	PCRE_G(error_code) = PHP_PCRE_NO_ERROR;
	cairo_libxml_errors *xml = globals_of("libxml", sizeof(cairo_libxml_errors));
	if (xml != NULL) {
		smart_str_free(&xml->error_buffer);
		if (xml->error_list != NULL) {
			zend_llist_clean(xml->error_list);
		}
	}
	cairo_openssl_errors *ssl = globals_of("openssl", sizeof(cairo_openssl_errors));
	if (ssl != NULL) {
		if (ssl->errors != NULL) {
			pefree(ssl->errors, 1);
			ssl->errors = NULL;
		}
		if (ssl->errors_mark != NULL) {
			pefree(ssl->errors_mark, 1);
			ssl->errors_mark = NULL;
		}
	}
}

cairo_last_errors *cairo_last_errors_take(void)
{
	kept *k = cairo_last_errors_test_no_memory != NULL && cairo_last_errors_test_no_memory() ? NULL : malloc(sizeof(*k));
	if (k == NULL) {
		return NULL;
	}
	k->prev = NULL;
	k->next = first;
	if (first != NULL) {
		first->prev = k;
	}
	first = k;
	cairo_last_errors *into = &k->errors;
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
	return into;
}

static void give(cairo_last_errors *from)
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

// Lets go of what a state holds. After a fatal error the request's memory
// is PHP's to drop as it is: only what is outside it is freed then.
static void drop(cairo_last_errors *e, bool request_memory)
{
	if (request_memory) {
		if (e->message != NULL) {
			zend_string_release(e->message);
		}
		if (e->file != NULL) {
			zend_string_release(e->file);
		}
		smart_str_free(&e->xml_message);
		if (e->xml) {
			zend_llist_destroy(&e->xml_errors);
		}
	} else if (e->xml && e->xml_errors.dtor != NULL) {
		for (zend_llist_element *el = e->xml_errors.head; el != NULL; el = el->next) {
			e->xml_errors.dtor(el->data);   // libxml's own strings
		}
	}
	if (e->ssl != NULL) {
		pefree(e->ssl, 1);
	}
	if (e->ssl_mark != NULL) {
		pefree(e->ssl_mark, 1);
	}
}

void cairo_last_errors_end(cairo_last_errors *own, bool back)
{
	kept *k = (kept *)own;
	if (back) {
		give(own);
	} else {
		drop(own, true);
	}
	if (k->prev != NULL) {
		k->prev->next = k->next;
	} else {
		first = k->next;
	}
	if (k->next != NULL) {
		k->next->prev = k->prev;
	}
	free(k);
}

// Whether the thread holds no last error: what a switch between two
// requests asks first (fiber_local.c), and the answer is nearly always yes.
// libxml's and openssl's globals are looked up once a thread.
static bool empty(void)
{
	if (PG(last_error_message) != NULL || PG(last_error_type) != 0 || PCRE_G(error_code) != PHP_PCRE_NO_ERROR) {
		return false;
	}
#if PHP_VERSION_ID >= 80600
	if (JSON_G(error_details).code != PHP_JSON_ERROR_NONE) {
		return false;
	}
#else
	if (JSON_G(error_code) != PHP_JSON_ERROR_NONE) {
		return false;
	}
#endif
	static __thread bool looked;
	static __thread cairo_libxml_errors *xml;
	static __thread cairo_openssl_errors *ssl;
	if (!looked) {
		xml = globals_of("libxml", sizeof(cairo_libxml_errors));
		ssl = globals_of("openssl", sizeof(cairo_openssl_errors));
		looked = true;
	}
	if (xml != NULL && ((xml->error_list != NULL && zend_llist_count(xml->error_list) > 0) || xml->error_buffer.s != NULL)) {
		return false;
	}
	return ssl == NULL || ssl->errors == NULL;
}

static void *keep_take(void)
{
	cairo_last_errors *taken = cairo_last_errors_take();
	if (taken == NULL) {
		forget();
	}
	return taken;
}

static void keep_give(void *state)
{
	cairo_last_errors_end(state, true);
}

static void keep_drop(void *state)
{
	cairo_last_errors_end(state, false);
}

// cairo_last_errors_forget(): an offload thread runs the jobs of every
// request on PHP's main context, where nothing moves the state between
// them, so each job begins with none (php/timeslice.php, beforeJob()).
PHP_FUNCTION(cairo_last_errors_forget)
{
	ZEND_PARSE_PARAMETERS_NONE();
	forget();
}

const cairo_request_keeps cairo_last_errors_state = {
	.empty = empty, .take = keep_take, .give = keep_give, .drop = keep_drop,
};

void cairo_last_errors_shutdown(void)
{
	while (first != NULL) {
		kept *k = first;
		first = k->next;
		drop(&k->errors, !CG(unclean_shutdown));
		free(k);
	}
}
