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

// libxml2's own last error, which libxml_get_last_error() reads on PHP 8.3,
// and from 8.4 on where the app has not asked for internal errors: the
// library's, per thread, and no part of PHP's globals. The binary has the
// functions where libxml2 is linked in; where it came with a library that
// PHP loaded, a weak reference stays NULL and they are looked up among the
// loaded libraries. NULL where PHP has no libxml. The thread's own error is
// libxml2's memory, which xmlGetLastError() points to while it holds one:
// a state keeps a copy (xmlCopyError(), libxml2's allocator), and is given
// back into that same place.
extern void xmlResetLastError(void) __attribute__((weak));
extern void *xmlGetLastError(void) __attribute__((weak));
extern int xmlCopyError(const void *from, void *to) __attribute__((weak));
extern void xmlResetError(void *err) __attribute__((weak));
extern void *__xmlLastError(void) __attribute__((weak));
static struct {
	cairo_xml_error *(*own)(void);   // the thread's own, set or not (2.9 to 2.13 have it)
	void (*reset_last)(void);
	cairo_xml_error *(*get_last)(void);
	int (*copy)(const cairo_xml_error *from, cairo_xml_error *to);
	void (*reset)(cairo_xml_error *err);
} xml2;
static pthread_once_t xml2_once = PTHREAD_ONCE_INIT;
static __thread cairo_xml_error *xml2_own;   // the thread's own, once seen

static void find_xml2(void)
{
	void (*reset_last)(void) = xmlResetLastError != NULL ? xmlResetLastError : (void (*)(void))dlsym(RTLD_DEFAULT, "xmlResetLastError");
	void *get_last = xmlGetLastError != NULL ? (void *)xmlGetLastError : dlsym(RTLD_DEFAULT, "xmlGetLastError");
	void *copy = xmlCopyError != NULL ? (void *)xmlCopyError : dlsym(RTLD_DEFAULT, "xmlCopyError");
	void *reset = xmlResetError != NULL ? (void *)xmlResetError : dlsym(RTLD_DEFAULT, "xmlResetError");
	void *own = __xmlLastError != NULL ? (void *)__xmlLastError : dlsym(RTLD_DEFAULT, "__xmlLastError");
	if (reset_last != NULL && get_last != NULL && copy != NULL && reset != NULL) {
		xml2.own = (cairo_xml_error *(*)(void))own;
		xml2.reset_last = reset_last;
		xml2.get_last = (cairo_xml_error *(*)(void))get_last;
		xml2.copy = (int (*)(const cairo_xml_error *, cairo_xml_error *))copy;
		xml2.reset = (void (*)(cairo_xml_error *))reset;
	}
}

// The globals of the extensions on this thread, looked up once a PHP request
// (cairo_last_errors_shutdown() forgets them): the module registry is
// complete before any thread starts, a shared extension's included, and PHP
// has no dl() in a server.
typedef struct {
	bool looked;
	cairo_libxml_errors *xml;
	cairo_openssl_errors *ssl;
	cairo_intl_errors *intl;
	cairo_mysqli_errors *mysqli;
	cairo_errno_global *sockets, *posix;
	zend_date_globals *date;
} extension_globals;
static __thread extension_globals seen;

static extension_globals *globals(void)
{
	if (!seen.looked) {
		seen.xml = globals_of("libxml", sizeof(cairo_libxml_errors));
		seen.ssl = globals_of("openssl", sizeof(cairo_openssl_errors));
		seen.intl = globals_of("intl", sizeof(cairo_intl_errors));
		seen.mysqli = globals_of("mysqli", sizeof(cairo_mysqli_errors));
		seen.sockets = globals_of("sockets", sizeof(cairo_errno_global));
		seen.posix = globals_of("posix", sizeof(cairo_errno_global));
		seen.date = globals_of("date", sizeof(zend_date_globals));
		pthread_once(&xml2_once, find_xml2);
		if (xml2.own != NULL) {
			xml2_own = xml2.own();
		}
		seen.looked = true;
	}
	return &seen;
}

static void take_xml(cairo_last_errors *into)
{
	cairo_libxml_errors *g = globals()->xml;
	into->xml = g != NULL && g->error_list != NULL;
	if (g == NULL) {
		into->xml_message = (smart_str){0};   // drop() frees it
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
	cairo_libxml_errors *g = globals()->xml;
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
	cairo_openssl_errors *g = globals()->ssl;
	into->ssl = g != NULL ? g->errors : NULL;
	into->ssl_mark = g != NULL ? g->errors_mark : NULL;
	if (g != NULL) {
		g->errors = NULL;
		g->errors_mark = NULL;
	}
}

static void give_ssl(cairo_last_errors *from)
{
	cairo_openssl_errors *g = globals()->ssl;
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

// The thread's own, as a copy that the thread no longer holds. NULL when
// it holds none, or when there is no memory for the copy: then it is
// cleared all the same, as a state that cannot be taken is.
static void *take_xml2(void)
{
	globals();
	cairo_xml_error *own = xml2_own != NULL ? (xml2_own->code != 0 ? xml2_own : NULL)
		: xml2.get_last != NULL ? xml2.get_last() : NULL;
	if (own == NULL) {
		return NULL;
	}
	xml2_own = own;
	cairo_xml_error *copy = calloc(1, sizeof(*copy));
	if (copy != NULL && xml2.copy(own, copy) != 0) {
		xml2.reset(copy);
		free(copy);
		copy = NULL;
	}
	xml2.reset_last();
	return copy;
}

static void drop_xml2(void *copy)
{
	if (copy != NULL) {
		xml2.reset(copy);
		free(copy);
	}
}

static void give_xml2(void *copy)
{
	pthread_once(&xml2_once, find_xml2);
	if (xml2.reset_last != NULL) {
		xml2.reset_last();
	}
	if (copy != NULL && xml2_own != NULL) {
		xml2.copy(copy, xml2_own);
	}
	drop_xml2(copy);
}

// intl's last error. Its message is the request's memory, a zend_string
// from PHP 8.5 on and a char * before, freed only where intl says so.
static void free_intl(cairo_intl_error *e)
{
#if PHP_VERSION_ID >= 80500
	if (e->custom_error_message != NULL) {
		zend_string_release_ex(e->custom_error_message, false);
	}
#else
	if (e->free_custom_error_message && e->custom_error_message != NULL) {
		efree(e->custom_error_message);
	}
#endif
	memset(e, 0, sizeof(*e));
}

static void take_intl(cairo_last_errors *into)
{
	cairo_intl_errors *g = globals()->intl;
	if (g == NULL) {
		memset(&into->intl, 0, sizeof(into->intl));
		return;
	}
	into->intl = g->g_error;
	memset(&g->g_error, 0, sizeof(g->g_error));
}

static void give_intl(cairo_last_errors *from)
{
	cairo_intl_errors *g = globals()->intl;
	if (g == NULL) {
		free_intl(&from->intl);
		return;
	}
	free_intl(&g->g_error);
	g->g_error = from->intl;
}

// mysqli's error of the last connect, its message in request memory.
static void take_mysqli(cairo_last_errors *into)
{
	cairo_mysqli_errors *g = globals()->mysqli;
	into->mysqli_errno = g != NULL ? g->error_no : 0;
	into->mysqli_message = g != NULL ? g->error_msg : NULL;
	if (g != NULL) {
		g->error_no = 0;
		g->error_msg = NULL;
	}
}

static void give_mysqli(cairo_last_errors *from)
{
	cairo_mysqli_errors *g = globals()->mysqli;
	if (g == NULL) {
		if (from->mysqli_message != NULL) {
			efree(from->mysqli_message);
		}
		return;
	}
	if (g->error_msg != NULL) {
		efree(g->error_msg);
	}
	g->error_no = from->mysqli_errno;
	g->error_msg = from->mysqli_message;
}

// The sockets' and posix's errno of the thread's last call.
static void take_errnos(cairo_last_errors *into)
{
	extension_globals *g = globals();
	into->sockets_errno = g->sockets != NULL ? g->sockets->last_error : 0;
	into->posix_errno = g->posix != NULL ? g->posix->last_error : 0;
	if (g->sockets != NULL) {
		g->sockets->last_error = 0;
	}
	if (g->posix != NULL) {
		g->posix->last_error = 0;
	}
}

static void give_errnos(cairo_last_errors *from)
{
	extension_globals *g = globals();
	if (g->sockets != NULL) {
		g->sockets->last_error = from->sockets_errno;
	}
	if (g->posix != NULL) {
		g->posix->last_error = from->posix_errno;
	}
}

// What the last parse of a date said (DateTime::getLastErrors(), which
// Carbon reads after every date it makes from a format): timelib's list,
// which PHP builds on its own allocator, so it is the request's memory.
// timelib's own function for it is not one that libphp exports.
static void free_date(timelib_error_container *e)
{
	if (e == NULL) {
		return;
	}
	for (int i = 0; i < e->warning_count; i++) {
		efree(e->warning_messages[i].message);
	}
	for (int i = 0; i < e->error_count; i++) {
		efree(e->error_messages[i].message);
	}
	if (e->warning_messages != NULL) {
		efree(e->warning_messages);
	}
	if (e->error_messages != NULL) {
		efree(e->error_messages);
	}
	efree(e);
}

static void take_date(cairo_last_errors *into)
{
	zend_date_globals *g = globals()->date;
	into->date = g != NULL ? g->last_errors : NULL;
	if (g != NULL) {
		g->last_errors = NULL;
	}
}

static void give_date(cairo_last_errors *from)
{
	zend_date_globals *g = globals()->date;
	if (g == NULL) {
		free_date(from->date);
		return;
	}
	free_date(g->last_errors);
	g->last_errors = from->date;
}

// What a switch between requests could not take is cleared: the request
// that runs next reads none of it, and the one it was left by loses it.
static void forget_xml(void)
{
	cairo_libxml_errors *xml = globals()->xml;
	if (xml != NULL) {
		smart_str_free(&xml->error_buffer);
		if (xml->error_list != NULL) {
			zend_llist_clean(xml->error_list);
		}
	}
}

static void forget_ssl(void)
{
	cairo_openssl_errors *ssl = globals()->ssl;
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

static void forget(void)
{
	cairo_last_errors none = {0};
	clear();
	pthread_once(&xml2_once, find_xml2);
	if (xml2.reset_last != NULL) {
		xml2.reset_last();
	}
	give_intl(&none);
	give_mysqli(&none);
	give_errnos(&none);
	give_date(&none);
#if PHP_VERSION_ID >= 80600
	php_json_error_details_clear(&JSON_G(error_details));
#else
	JSON_G(error_code) = PHP_JSON_ERROR_NONE;
#endif
	PCRE_G(error_code) = PHP_PCRE_NO_ERROR;
	forget_xml();
	forget_ssl();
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
	into->xml_last = take_xml2();
	take_intl(into);
	take_mysqli(into);
	take_errnos(into);
	take_date(into);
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
	give_xml2(from->xml_last);
	from->xml_last = NULL;
	give_intl(from);
	give_mysqli(from);
	give_errnos(from);
	give_date(from);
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
		free_intl(&e->intl);
		if (e->mysqli_message != NULL) {
			efree(e->mysqli_message);
		}
		free_date(e->date);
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
	drop_xml2(e->xml_last);
	e->xml_last = NULL;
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
// The extensions' globals are looked up once a PHP request (globals()), and
// libxml2's own error is a read of its code, not a call.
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
	extension_globals *g = globals();
	cairo_libxml_errors *xml = g->xml;
	cairo_openssl_errors *ssl = g->ssl;
	cairo_intl_errors *intl = g->intl;
	cairo_mysqli_errors *mysqli = g->mysqli;
	cairo_errno_global *sockets = g->sockets, *posix = g->posix;
	if (xml != NULL && ((xml->error_list != NULL && zend_llist_count(xml->error_list) > 0) || xml->error_buffer.s != NULL)) {
		return false;
	}
	if (ssl != NULL && ssl->errors != NULL) {
		return false;
	}
	if (intl != NULL && (intl->g_error.code != 0 || intl->g_error.custom_error_message != NULL)) {
		return false;
	}
	if (mysqli != NULL && (mysqli->error_no != 0 || mysqli->error_msg != NULL)) {
		return false;
	}
	if ((sockets != NULL && sockets->last_error != 0) || (posix != NULL && posix->last_error != 0)) {
		return false;
	}
	if (g->date != NULL && g->date->last_errors != NULL) {
		return false;
	}
	// libxml2's own: a read of its code where the thread's error is known
	// (__xmlLastError()), and a call only where libxml2 does not export it.
	if (xml2_own != NULL) {
		return xml2_own->code == 0;
	}
	return xml2.get_last == NULL || xml2.get_last() == NULL;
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
	seen.looked = false;   // looked up again for the thread's next PHP request
	while (first != NULL) {
		kept *k = first;
		first = k->next;
		drop(&k->errors, !CG(unclean_shutdown));
		free(k);
	}
}
