// PDO transactions on a thread whose PHP request serves many requests.
//
// Under PHP-FPM a transaction cannot outlive its request: the connection
// closes with the request and the database rolls back. In fiber and
// isolated mode a PDO can be kept from one request to the next, with a
// transaction that its request began and never ended. So each
// beginTransaction() is told to the request that runs it, which rolls back
// what it left open when it ends, a commit() says that nothing is left, and
// rollBack() runs under a context that the request's end does not end
// (php/transactions.php has them).
//
// Not where the PHP request is the request's own (classic mode, a script of
// `cairo php`): PHP ends the connections there, as under PHP-FPM.

#include <dlfcn.h>
#include <pthread.h>
#include <string.h>

#include <php.h>
#include <SAPI.h>
#include <ext/pdo/php_pdo_driver.h>

#include "extension.h"
#include "pdo_transactions.h"

// Cairo\Internal\Transactions::began(), ::ended() and ::rollBack() of the
// thread's PHP request, looked up on first use.
static __thread zend_function *began_fn, *ended_fn, *rollback_fn;

static zend_function *method(zend_function **cached, const char *name, size_t len)
{
	if (*cached == NULL) {
		zend_string *class = zend_string_init(ZEND_STRL("Cairo\\Internal\\Transactions"), 0);
		zend_class_entry *ce = zend_lookup_class(class);
		zend_string_release(class);
		if (ce != NULL) {
			*cached = zend_hash_str_find_ptr(&ce->function_table, name, len);
		}
	}
	return *cached;
}

static bool ends_with_php(void)
{
	return cairo_request_is_php() || strcmp(sapi_module.name, "cli") == 0;
}

// Tells Transactions::<name>() of the call on this PDO that just worked.
static void tell(zend_function **cached, const char *name, size_t len, INTERNAL_FUNCTION_PARAMETERS)
{
	if (EG(exception) != NULL || Z_TYPE_P(return_value) != IS_TRUE) {
		return;
	}
	zend_function *fn = method(cached, name, len);
	if (fn != NULL) {
		zval ret;
		ZVAL_UNDEF(&ret);
		zend_call_known_function(fn, NULL, fn->common.scope, &ret, 1, ZEND_THIS, NULL);
		zval_ptr_dtor(&ret);
	}
}

void cairo_pdo_begin(zif_handler begin, INTERNAL_FUNCTION_PARAMETERS)
{
	begin(INTERNAL_FUNCTION_PARAM_PASSTHRU);
	if (!ends_with_php()) {
		tell(&began_fn, ZEND_STRL("began"), INTERNAL_FUNCTION_PARAM_PASSTHRU);
	}
}

void cairo_pdo_commit(zif_handler commit, INTERNAL_FUNCTION_PARAMETERS)
{
	commit(INTERNAL_FUNCTION_PARAM_PASSTHRU);
	// A thread that was told of no transaction has none to forget.
	if (began_fn != NULL) {
		tell(&ended_fn, ZEND_STRL("ended"), INTERNAL_FUNCTION_PARAM_PASSTHRU);
	}
}

// libpq's PQsocket(). The binary has it where libpq is linked in (the
// static binary, a PHP with pdo_pgsql built in). Where pdo_pgsql is an
// extension that PHP loaded, libpq came with it after the binary's own
// references were bound, and a weak one stays NULL: the function is looked
// up among the loaded libraries then. Once, at the first rollback on a
// pgsql connection, by when the driver is loaded and libpq with it.
extern int PQsocket(const void *conn) __attribute__((weak));
static int (*pq_socket)(const void *conn);
static pthread_once_t pq_socket_once = PTHREAD_ONCE_INIT;

static void find_pq_socket(void)
{
	pq_socket = PQsocket != NULL ? PQsocket : (int (*)(const void *))dlsym(RTLD_DEFAULT, "PQsocket");
}

// Whether a fiber waits inside libpq on the connection of dbh, a pdo_pgsql
// one: a rollback now would enter libpq a second time on that connection,
// in the middle of the first fiber's call. The PGconn is the first field of
// the driver's handle from PHP 8.3 to 8.6 (php_pdo_pgsql_int.h, which a
// static PHP does not install).
static bool pgsql_in_use(pdo_dbh_t *dbh)
{
	if (dbh == NULL || dbh->driver == NULL || dbh->driver_data == NULL
		|| strcmp(dbh->driver->driver_name, "pgsql") != 0) {
		return false;
	}
	pthread_once(&pq_socket_once, find_pq_socket);
	void *conn = *(void **)dbh->driver_data;
	return pq_socket != NULL && conn != NULL && cairo_socket_armed(pq_socket(conn));
}

void cairo_pdo_rollback(zif_handler rollback, INTERNAL_FUNCTION_PARAMETERS)
{
	pdo_dbh_t *dbh = Z_PDO_DBH_P(ZEND_THIS);
	if (ZEND_NUM_ARGS() == 0 && pgsql_in_use(dbh)) {
		// As PDO reports an error of its driver: by the connection's error
		// mode. The transaction ends with the connection, which the waiting
		// fiber's end cuts.
		pdo_raise_impl_error(dbh, NULL, "HY000", "another fiber waits on this connection: its transaction ends with the connection");
		RETURN_FALSE;
	}
	// With arguments PDO's own refuses the call; where no wait parks its
	// fiber, the stack's deadline is the only end there is.
	zend_function *fn = ZEND_NUM_ARGS() != 0 || ends_with_php() || !cairo_fiber_parks()
		? NULL
		: method(&rollback_fn, ZEND_STRL("rollback"));
	if (fn != NULL) {
		zval ret;
		ZVAL_UNDEF(&ret);
		zend_call_known_function(fn, NULL, fn->common.scope, &ret, 1, ZEND_THIS, NULL);
		if (EG(exception) != NULL) {
			zval_ptr_dtor(&ret);
			RETURN_THROWS();
		}
		if (Z_TYPE(ret) != IS_NULL) {
			RETURN_COPY_VALUE(&ret);
		}
	}
	rollback(INTERNAL_FUNCTION_PARAM_PASSTHRU);
}

static void pdo_transactions_request_end(void)
{
	began_fn = ended_fn = rollback_fn = NULL;   // functions of the request's classes
}

const cairo_extension cairo_pdo_transactions = {.request_end = pdo_transactions_request_end};
