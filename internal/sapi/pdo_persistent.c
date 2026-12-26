// Persistent PDO connections on a thread whose requests run at the same time.
//
// PHP keeps a persistent PDO connection (PDO::ATTR_PERSISTENT) in a list of
// its thread, under a key made of the DSN, the user, the password and the
// app's own name for it, and hands it to every PDO made with the same. It
// counts the PDO objects that hold it. Under PHP-FPM one request at a time
// holds it. Here the requests of a thread, and the tasks of a request, run
// at the same time, and two things follow.
//
// PHP lists the connection once it is connected. Two PDOs that connect the
// same key while the other's connect waits on its fiber both find none, and
// the second one listed replaces the first, which PHP frees under the PDO
// that holds it. And two PDOs that hold the one connection would send their
// queries on one socket.
//
// So a PDO gets the persistent connection only while no other PDO holds it
// and none is connecting it. Otherwise it gets a connection of its own,
// made as if it had not asked for a persistent one, which ends with it. The
// request that holds the persistent one keeps it, and the next PDO made
// after it is let go gets it again.

#include <php.h>
#include <php_ini.h>
#include <ext/pdo/php_pdo_driver.h>

#include "pdo_persistent.h"
#include "own.h"

// A connect of a persistent key under way, on the stack of the fiber that
// makes it. The key is borrowed from the call that connects.
typedef struct connecting {
	zend_string *key;
	struct connecting *next;
} connecting;

REQUEST_PTR(connecting *, under_way);

// PDO's type of the entries in the persistent list; PHP does not export it.
static int list_type(void)
{
	static int type = -1;   // the same in every thread: a race only writes it twice
	if (type == -1) {
		type = zend_fetch_list_dtor_id("PDO persistent database");
	}
	return type;
}

// The DSN that PHP puts in the key, as PDO's constructor resolves it: an
// alias from php.ini (pdo.dsn.name). NULL where PHP would fail, which it
// then does by itself, and for a DSN read from a URI, which PHP reads.
static const char *data_source(zval *dsn, bool *unknown)
{
	const char *source = Z_STRVAL_P(dsn);
	if (strchr(source, ':') == NULL) {
		char alias[512];
		char *ini = NULL;
		snprintf(alias, sizeof(alias), "pdo.dsn.%s", source);
		if (cfg_get_string(alias, &ini) == FAILURE || strchr(ini, ':') == NULL) {
			return NULL;
		}
		source = ini;
	}
	if (strncmp(source, "uri:", 4) == 0) {
		*unknown = true;
		return NULL;
	}
	return source;
}

static const char *string_or_empty(zval *arg)
{
	return arg != NULL && Z_TYPE_P(arg) == IS_STRING ? Z_STRVAL_P(arg) : "";
}

static bool string_or_null(zval *arg)
{
	return arg == NULL || Z_TYPE_P(arg) == IS_STRING || Z_TYPE_P(arg) == IS_NULL;
}

typedef enum { NOT_PERSISTENT, PERSISTENT, UNKNOWN_KEY } persistence;

// Whether the PDO being made asks for a persistent connection, and under
// which key (*key), by PDO's own rules.
static persistence asked(zend_execute_data *execute_data, zval *v, str_slot *key)
{
	zval *dsn = ZEND_CALL_ARG(execute_data, 1);
	zval *user = ZEND_NUM_ARGS() >= 2 ? ZEND_CALL_ARG(execute_data, 2) : NULL;
	zval *password = ZEND_NUM_ARGS() >= 3 ? ZEND_CALL_ARG(execute_data, 3) : NULL;
	bool named = Z_TYPE_P(v) == IS_STRING && Z_STRLEN_P(v) > 0
		&& !is_numeric_string(Z_STRVAL_P(v), Z_STRLEN_P(v), NULL, NULL, 0);
	if (!named) {
		if (Z_TYPE_P(v) == IS_ARRAY || Z_TYPE_P(v) == IS_OBJECT || Z_TYPE_P(v) == IS_RESOURCE) {
			return zend_is_true(v) ? UNKNOWN_KEY : NOT_PERSISTENT;
		}
		if (zval_get_long(v) == 0) {
			return NOT_PERSISTENT;
		}
	}
	// Arguments of another type are converted by PDO, or refused.
	if (Z_TYPE_P(dsn) != IS_STRING || !string_or_null(user) || !string_or_null(password)) {
		return UNKNOWN_KEY;
	}
	bool unknown = false;
	const char *source = data_source(dsn, &unknown);
	if (source == NULL) {
		return unknown ? UNKNOWN_KEY : NOT_PERSISTENT;
	}
	if (named) {
		str_new(key, zend_strpprintf, 0, "PDO:DBH:DSN=%s:%s:%s:%s", source, string_or_empty(user), string_or_empty(password), Z_STRVAL_P(v));
	} else {
		str_new(key, zend_strpprintf, 0, "PDO:DBH:DSN=%s:%s:%s", source, string_or_empty(user), string_or_empty(password));
	}
	return PERSISTENT;
}

// Whether a PDO holds the connection listed under key, or one is being
// connected under it.
static bool taken(zend_string *key)
{
	for (connecting *c = under_way; c != NULL; c = c->next) {
		if (zend_string_equals(c->key, key)) {
			return true;
		}
	}
	zend_resource *le = zend_hash_find_ptr(&EG(persistent_list), key);
	if (le == NULL || le->type != list_type()) {
		return false;
	}
	return ((pdo_dbh_t *)le->ptr)->refcount > 1;   // the list's own count, and one per PDO
}

// Makes the PDO with options that do not ask for a persistent connection:
// the call has a copy of them for its length, and the app's back afterwards.
static void own_connection(zif_handler make, INTERNAL_FUNCTION_PARAMETERS)
{
	zval *options = ZEND_CALL_ARG(execute_data, 4);
	OWN_ARR(copy);
	OWN_VAL(other);
	arr_copy(&copy, Z_ARRVAL_P(options));
	zend_hash_index_del(arr_of(&copy), PDO_ATTR_PERSISTENT);
	val_set_arr(&other, &copy);
	val_swap(options, &other);
	make(INTERNAL_FUNCTION_PARAM_PASSTHRU);
	val_swap(options, &other);
}

// The connect that mine notes is over.
static void connected(const connecting *mine)
{
	for (connecting **at = &under_way; *at != NULL; at = &(*at)->next) {
		if (*at == mine) {
			*at = mine->next;
			return;
		}
	}
}

void cairo_pdo_open(zif_handler make, INTERNAL_FUNCTION_PARAMETERS)
{
	zval *options = ZEND_NUM_ARGS() >= 4 ? ZEND_CALL_ARG(execute_data, 4) : NULL;
	zval *v = options != NULL && Z_TYPE_P(options) == IS_ARRAY
		? zend_hash_index_find_deref(Z_ARRVAL_P(options), PDO_ATTR_PERSISTENT)
		: NULL;
	OWN_STR(key);
	persistence p = v != NULL ? asked(execute_data, v, str_out(&key)) : NOT_PERSISTENT;
	if (p == NOT_PERSISTENT) {
		make(INTERNAL_FUNCTION_PARAM_PASSTHRU);
		return;
	}
	if (p == UNKNOWN_KEY || taken(str_of(&key))) {
		str_drop(&key);
		own_connection(make, INTERNAL_FUNCTION_PARAM_PASSTHRU);
		return;
	}
	connecting mine = {str_of(&key), under_way};
	under_way = &mine;
	// mine is on this fiber's stack, and a fatal error on the way has PHP
	// free the stack while code of the app still runs: it is taken off first.
	zend_try {
		make(INTERNAL_FUNCTION_PARAM_PASSTHRU);
	} zend_catch {
		connected(&mine);
		zend_bailout();
	} zend_end_try();
	connected(&mine);
}

// The connects under way were on the stacks of the request's fibers, their
// keys in its memory: forgotten as those stacks are freed, and once the
// request has ended (a REQUEST_PTR).
static void forget_connects(void)
{
	under_way = NULL;
}

const cairo_extension cairo_pdo_persistent = {.stacks_freed = forget_connects};
