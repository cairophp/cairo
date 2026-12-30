// The "last error" of a call, moved with a fiber that is made to give way:
// see last_errors.h.

#include <dlfcn.h>
#include <pthread.h>
#include <php.h>
#include <ext/date/php_date.h>
#include <ext/json/php_json.h>
#include <ext/pcre/php_pcre.h>
#include <zend_llist.h>
#include <zend_smart_str.h>
#include "last_errors.h"
#include "call_places.h"
#include "copied_layouts.h"
#include "own_handlers.h"
#include "own.h"

// A copy of libxml2's own last error of a thread, in libc's memory.
LIBC_SLOT(cairo_xml_error, xml_copy);

// What was taken from the thread. PHP's strings and built text are in
// slots of the layer; the fields that are PHP's own shapes (openssl's and
// timelib's memory, intl's error, mysqli's message) are moved and dropped
// with the words for a field.
struct cairo_last_errors {
	int type;
	uint32_t lineno;
	str_slot message;
	str_slot file;
#if PHP_VERSION_ID >= 80600
	php_json_error_details json;
#else
	php_json_error_code json;
#endif
	php_pcre_error_code pcre;
	bool xml;                // libxml keeps a list (internal errors are on)
	zend_llist xml_errors;   // its errors, moved out of the list
	text_slot xml_message;   // the message libxml is putting together
	void *ssl, *ssl_mark;    // openssl's errors and their mark (persistent)
	xml_copy xml_last;       // a copy of libxml2's own, or none
	cairo_intl_error intl;   // intl's last error (its message in request memory)
	zend_long mysqli_errno;  // the error of mysqli's last connect
	char *mysqli_message;    // (request memory)
	int sockets_errno;       // socket_last_error()
	int posix_errno;         // posix_get_last_error()
	timelib_error_container *date;   // DateTime::getLastErrors() (request memory)
	cairo_call_places places;        // no error: what functions keep for their next call
	cairo_own_handlers handlers;     // the error handlers that the request set
};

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
		return;
	}
	text_move_at(text_of(&into->xml_message), &g->error_buffer);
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
	text_move_at(&g->error_buffer, text_of(&from->xml_message));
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
	if (g != NULL) {
		mem_move_persistent(into->ssl, g->errors);
		mem_move_persistent(into->ssl_mark, g->errors_mark);
	}
}

static void give_ssl(cairo_last_errors *from)
{
	cairo_openssl_errors *g = globals()->ssl;
	if (g == NULL) {
		return;
	}
	mem_move_persistent(g->errors, from->ssl);
	mem_move_persistent(g->errors_mark, from->ssl_mark);
}

static void clear(void)
{
	str_drop(&PG(last_error_message));
	str_drop(&PG(last_error_file));
	PG(last_error_type) = 0;
	PG(last_error_lineno) = 0;
}

// A state that was taken and is not back yet, in the thread's list of them:
// the list owns the first, and each the one after it.
LIBC_SLOT(struct kept, kept_slot);
typedef struct kept {
	cairo_last_errors errors;   // first: a state's address is its entry's
	struct kept *prev;          // borrowed: the way back
	kept_slot next;
} kept;
static __thread kept_slot first;

// The tests' binary defines it (test/probe/main_errors.go) to have the
// next take find no memory, which no test can make happen otherwise.
extern bool cairo_last_errors_test_no_memory(void) __attribute__((weak));

// The thread's own, as a copy that the thread no longer holds, into a slot
// that is empty. None when the thread holds none, or when there is no
// memory for the copy: then it is cleared all the same, as a state that
// cannot be taken is.
static void take_xml2(xml_copy *into)
{
	globals();
	cairo_xml_error *own = xml2_own != NULL ? (xml2_own->code != 0 ? xml2_own : NULL)
		: xml2.get_last != NULL ? xml2.get_last() : NULL;
	if (own == NULL) {
		return;
	}
	xml2_own = own;
	OWN_LIBC_ONE(cairo_xml_error, copy);
	if (libc_one(copy)) {
		if (xml2.copy(own, &libc_at(copy)) == 0) {
			libc_keep(*into, copy);
		} else {
			xml2.reset(&libc_at(copy));   // the strings it got as far as copying
		}
	}
	xml2.reset_last();
}

static void drop_xml2(xml_copy *copy)
{
	if (libc_in(*copy) != NULL) {
		xml2.reset(libc_in(*copy));   // its strings are libxml2's
		libc_drop(*copy);
	}
}

static void give_xml2(xml_copy *copy)
{
	pthread_once(&xml2_once, find_xml2);
	if (xml2.reset_last != NULL) {
		xml2.reset_last();
	}
	if (libc_in(*copy) != NULL && xml2_own != NULL) {
		xml2.copy(libc_in(*copy), xml2_own);
	}
	drop_xml2(copy);
}

// intl's last error. Its message is the request's memory, a zend_string
// from PHP 8.5 on and a char * before, freed only where intl says so.
static void free_intl(cairo_intl_error *e)
{
#if PHP_VERSION_ID >= 80500
	str_drop(&e->custom_error_message);
#else
	if (e->free_custom_error_message) {
		mem_drop(e->custom_error_message);
	}
#endif
	memset(e, 0, sizeof(*e));
}

static void take_intl(cairo_last_errors *into)
{
	cairo_intl_errors *g = globals()->intl;
	if (g != NULL) {
		into->intl = g->g_error;
		memset(&g->g_error, 0, sizeof(g->g_error));
	}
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
	if (g != NULL) {
		into->mysqli_errno = g->error_no;
		g->error_no = 0;
		mem_move(into->mysqli_message, g->error_msg);
	}
}

static void give_mysqli(cairo_last_errors *from)
{
	cairo_mysqli_errors *g = globals()->mysqli;
	if (g == NULL) {
		mem_drop(from->mysqli_message);
		return;
	}
	g->error_no = from->mysqli_errno;
	mem_move(g->error_msg, from->mysqli_message);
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
// timelib's own function for it is not one that libphp exports. The place
// holds the list until the last of what it holds is freed.
static void free_date(timelib_error_container **place)
{
	timelib_error_container *e = *place;
	if (e == NULL) {
		return;
	}
	for (int i = 0; i < e->warning_count; i++) {
		mem_drop(e->warning_messages[i].message);
	}
	for (int i = 0; i < e->error_count; i++) {
		mem_drop(e->error_messages[i].message);
	}
	mem_drop(e->warning_messages);
	mem_drop(e->error_messages);
	mem_drop(*place);
}

static void take_date(cairo_last_errors *into)
{
	zend_date_globals *g = globals()->date;
	if (g != NULL) {
		mem_move(into->date, g->last_errors);
	}
}

static void give_date(cairo_last_errors *from)
{
	zend_date_globals *g = globals()->date;
	if (g == NULL) {
		free_date(&from->date);
		return;
	}
	free_date(&g->last_errors);
	mem_move(g->last_errors, from->date);
}

// What a switch between requests could not take is cleared: the request
// that runs next reads none of it, and the one it was left by loses it.
static void forget_xml(void)
{
	cairo_libxml_errors *xml = globals()->xml;
	if (xml != NULL) {
		text_drop_at(&xml->error_buffer);
		if (xml->error_list != NULL) {
			zend_llist_clean(xml->error_list);
		}
	}
}

static void forget_ssl(void)
{
	cairo_openssl_errors *ssl = globals()->ssl;
	if (ssl != NULL) {
		mem_drop_persistent(ssl->errors);
		mem_drop_persistent(ssl->errors_mark);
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
	cairo_call_places_forget();
}

cairo_last_errors *cairo_last_errors_take(void)
{
	OWN_LIBC_ONE(kept, made);
	if ((cairo_last_errors_test_no_memory != NULL && cairo_last_errors_test_no_memory()) || !libc_one(made)) {
		return NULL;
	}
	kept *k = &libc_at(made);
	if (libc_in(first) != NULL) {
		libc_in(first)->prev = k;
	}
	libc_move(k->next, first);
	libc_keep(first, made);
	cairo_last_errors *into = &k->errors;
	into->type = PG(last_error_type);
	into->lineno = (uint32_t)PG(last_error_lineno);
	str_move(&into->message, &PG(last_error_message));
	str_move(&into->file, &PG(last_error_file));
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
	take_xml2(&into->xml_last);
	take_intl(into);
	take_mysqli(into);
	take_errnos(into);
	take_date(into);
	cairo_call_places_take(&into->places);
	cairo_own_handlers_take(&into->handlers);
	return into;
}

static void give(cairo_last_errors *from)
{
	clear();
	PG(last_error_type) = from->type;
	PG(last_error_lineno) = from->lineno;
	str_move(&PG(last_error_message), &from->message);
	str_move(&PG(last_error_file), &from->file);
#if PHP_VERSION_ID >= 80600
	JSON_G(error_details) = from->json;
#else
	JSON_G(error_code) = from->json;
#endif
	PCRE_G(error_code) = from->pcre;
	give_xml(from);
	give_ssl(from);
	give_xml2(&from->xml_last);
	give_intl(from);
	give_mysqli(from);
	give_errnos(from);
	give_date(from);
	cairo_call_places_give(&from->places);
	cairo_own_handlers_give(&from->handlers);
}

// Lets go of what a state holds. After a fatal error the request's memory
// is PHP's to drop as it is: only what is outside it is freed then.
static void drop(cairo_last_errors *e, bool request_memory)
{
	if (request_memory) {
		str_drop(&e->message);
		str_drop(&e->file);
		text_drop(&e->xml_message);
		if (e->xml) {
			zend_llist_destroy(&e->xml_errors);
		}
		free_intl(&e->intl);
		mem_drop(e->mysqli_message);
		free_date(&e->date);
		cairo_own_handlers_drop(&e->handlers);
	} else if (e->xml && e->xml_errors.dtor != NULL) {
		for (zend_llist_element *el = e->xml_errors.head; el != NULL; el = el->next) {
			e->xml_errors.dtor(el->data);   // libxml's own strings
		}
	}
	mem_drop_persistent(e->ssl);
	mem_drop_persistent(e->ssl_mark);
	drop_xml2(&e->xml_last);
	cairo_call_places_drop(&e->places, request_memory);
}

void cairo_last_errors_end(cairo_last_errors *own, bool back)
{
	kept *k = (kept *)own;
	if (back) {
		give(own);
	} else {
		drop(own, true);
	}
	kept_slot *at = k->prev != NULL ? &k->prev->next : &first;
	OWN_LIBC_ONE(kept, out);
	libc_take(out, *at);
	libc_move(*at, k->next);
	if (libc_in(*at) != NULL) {
		libc_in(*at)->prev = k->prev;
	}
}

// Whether the thread holds no last error, and no place of a function's: what a switch between two
// requests asks first (fiber_local.c), and the answer is nearly always yes.
// The extensions' globals are looked up once a PHP request (globals()), and
// libxml2's own error is a read of its code, not a call.
static bool empty(void)
{
	if (!cairo_call_places_empty() || !cairo_own_handlers_empty()) {
		return false;
	}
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
		cairo_own_handlers lost = {0};
		cairo_own_handlers_take(&lost);
		cairo_own_handlers_drop(&lost);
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
	.empty = empty, .take = keep_take, .give = keep_give, .drop = keep_drop, .stays = cairo_own_handlers_stay,
};

void cairo_last_errors_shutdown(void)
{
	cairo_own_handlers_shutdown();
	seen.looked = false;   // looked up again for the thread's next PHP request
	while (libc_in(first) != NULL) {
		OWN_LIBC_ONE(kept, out);
		libc_take(out, first);
		libc_move(first, libc_at(out).next);
		drop(&libc_at(out).errors, !CG(unclean_shutdown));
	}
}
