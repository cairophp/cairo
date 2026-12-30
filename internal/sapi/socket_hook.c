// Socket hooks: PHP's tcp, unix and TLS stream transports without blocking.
//
// Cairo re-registers the tcp and unix stream transports. Streams are still
// created by PHP's own socket code, but get a copy of its ops whose read and
// write first wait for the descriptor in the thread's own epoll
// (Waits::socket()), suspending only the calling fiber. Everything built on PHP streams benefits: mysqlnd (PDO MySQL,
// mysqli), Predis and phpredis, fsockopen(), stream_socket_client(). The
// connect itself still blocks for now.

#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <poll.h>
#include <pthread.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <php.h>
#include <php_network.h>
#include <ext/standard/php_fopen_wrappers.h>
#include <zend_smart_str.h>
#include "hooks.h"
#include "persistent_stream.h"
#include "tls_options.h"
#include "wire.h"
#include "_cgo_export.h"
#include "own.h"

// unsafe: each writes its error as a C.CString() for its caller to free, or
// leaves the place as it is (hookops.go).
FILLS_LIBC(goDialTLS);
FILLS_LIBC(goStartTLS);
FILLS_LIBC(goStopTLS);

// What a hooked ops table is for. TLS streams are plain sockets to Go, which
// does the TLS; the kind also carries the protocol version the transport
// name asked for (tlsv1.2:// and so on).
enum {
	SOCK_TCP, SOCK_UNIX, SOCK_TLS, SOCK_TLS10, SOCK_TLS11, SOCK_TLS12, SOCK_TLS13, SOCK_KINDS
};

#define CAIRO_MAX_SOCK_OPS 16
static const php_stream_ops *sock_ops_orig[CAIRO_MAX_SOCK_OPS];
static php_stream_ops sock_ops_hooked[CAIRO_MAX_SOCK_OPS];
static int sock_ops_kind[CAIRO_MAX_SOCK_OPS];
static int sock_ops_count;

static const php_stream_ops *find_orig_ops(const php_stream_ops *hooked)
{
	// Entries never move once added, so a hooked pointer maps to its index.
	for (int i = 0; i < CAIRO_MAX_SOCK_OPS; i++) {
		if (&sock_ops_hooked[i] == hooked) {
			return sock_ops_orig[i];
		}
	}
	return NULL;
}

// Hooks::wait and Hooks::waitPgsql as this PHP request found them at its first wait: a wait is too
// frequent to look the method up by its name each time. The class is the
// request's, so its end forgets it.
REQUEST_PTR(zend_function *, wait_fn);
REQUEST_PTR(zend_function *, wait_pgsql_fn);

// The tick of cairo_mono_ns()'s clock that comes timeout seconds after now.
// INT64_MAX, which never comes, for no timeout (below 0) and for one that
// the clock cannot count to: PHP_INT_MAX seconds is how code says "never".
static int64_t timeout_ends(int64_t now, double timeout)
{
	// In whole seconds, which a double holds exactly, so that the product
	// below stays within what is left of the clock.
	double room = (double)((INT64_MAX - now) / 1000000000);
	if (!(timeout >= 0 && timeout < room)) {
		return INT64_MAX;
	}
	return now + (int64_t)(timeout * 1e9);
}

// A wait that no fiber can be parked for: of a classic request on its
// thread's own stack, or in a fiber that the app made (new Fiber). The
// thread waits, as PHP would, but no longer than the request's deadline.
// Returns as cairo_hook_wait() does.
static int wait_on_stack(int fd, int write, double timeout)
{
	int64_t at = cairo_stack_deadline();
	if (at == 0) {
		return 0;
	}
	int64_t now = cairo_mono_ns();
	int64_t end = timeout_ends(now, timeout);
	struct pollfd pfd = {.fd = fd, .events = write ? POLLOUT : POLLIN};
	for (;;) {
		int64_t ms = ((end < at ? end : at) - now + 999999) / 1000000;
		int n = poll(&pfd, 1, ms < 0 ? 0 : ms > INT_MAX ? INT_MAX : (int)ms);
		if (n > 0 || (n < 0 && errno != EINTR)) {
			return 1;   // ready, or an error that the caller's read reports
		}
		now = cairo_mono_ns();
		if (now >= at) {
			cairo_throw_deadline();
			return -2;
		}
		if (now >= end) {
			return -1;
		}
	}
}

bool cairo_hook_ended(void)
{
	OWN_STR(name);
	str_set_lit(&name, "Cairo\\Context\\ContextException");
	zend_class_entry *ended = zend_lookup_class_ex(str_of(&name), NULL, ZEND_FETCH_CLASS_NO_AUTOLOAD);
	return ended != NULL && EG(exception) != NULL && instanceof_function(EG(exception)->ce, ended);
}

bool cairo_hook_fiber(void)
{
	return EG(active_fiber) != NULL && !cairo_hook_collecting();
}

bool cairo_hook_parks(void)
{
	return cairo_fiber_parks() && !cairo_hook_collecting();
}

int cairo_hook_wait(int fd, int write, double timeout, bool pgsql)
{
	if (!cairo_hook_parks()) {
		return wait_on_stack(fd, write, timeout);
	}
	zend_function **fn = pgsql ? &wait_pgsql_fn : &wait_fn;
	if (*fn == NULL) {
		OWN_STR(name);
		str_set_lit(&name, "Cairo\\Internal\\Hooks");
		zend_class_entry *hooks = zend_lookup_class(str_of(&name));
		*fn = hooks == NULL ? NULL : pgsql
			? zend_hash_str_find_ptr(&hooks->function_table, ZEND_STRL("waitpgsql"))
			: zend_hash_str_find_ptr(&hooks->function_table, ZEND_STRL("wait"));
		if (*fn == NULL) {
			return 0;
		}
	}
	OWN_ARGS(args, 3);
	ZVAL_LONG(arg(args, 0), (zend_long)fd);
	ZVAL_BOOL(arg(args, 1), write);
	ZVAL_DOUBLE(arg(args, 2), timeout);
	OWN_VAL(retval);
	if (!own_call_known(*fn, NULL, args, &retval)) {
		return cairo_hook_ended() ? -2 : -4;
	}
	return Z_TYPE_P(val_of(&retval)) == IS_LONG ? (int)Z_LVAL_P(val_of(&retval)) : 0;
}

void cairo_hook_cut(int fd)
{
	int saved = errno;
	char drop[4096];
	shutdown(fd, SHUT_RDWR);
	while (recv(fd, drop, sizeof(drop), MSG_DONTWAIT) > 0) {
	}
	errno = saved;
}

// A stream's socket was just found not ready: waits for it under the
// stream's own timeout.
static int cairo_wait_fd(php_netstream_data_t *sock, int write)
{
	double timeout = -1;
	if (sock->timeout.tv_sec != -1) {
		timeout = (double)sock->timeout.tv_sec + (double)sock->timeout.tv_usec / 1e6;
	}
	return cairo_hook_wait((int)sock->socket, write, timeout, false);
}

// Applies a connect result: a descriptor (>= 0) or an error message.
static void cairo_connect_result(php_netstream_data_t *sock, php_stream_xport_param *xparam, zval *result)
{
	if (Z_TYPE_P(result) == IS_LONG && Z_LVAL_P(result) >= 0) {
		sock->socket = (php_socket_t)Z_LVAL_P(result);
		xparam->outputs.returncode = 0;
		xparam->outputs.error_code = 0;
		return;
	}
	xparam->outputs.returncode = -1;
	xparam->outputs.error_code = ECONNREFUSED;
	if (!xparam->want_errortext) {
		return;
	}
	if (Z_TYPE_P(result) == IS_STRING) {
		str_share(&xparam->outputs.error_text, Z_STR_P(result));
	} else {
		str_set_lit(&xparam->outputs.error_text, "connect failed");
	}
}

// What Go answered a call of this thread with, as the hooks answer a fiber:
// the descriptor, or why there is none.
static void go_answer(zval *result, int fd, const char *why, const char *otherwise)
{
	if (fd >= 0) {
		ZVAL_LONG(result, fd);
	} else {
		ZVAL_STRING(result, why != NULL ? why : otherwise);
	}
}

// What a TLS call that this thread waits for asks Go: req with opts under
// "tls", in internal/wire's form, which carries a string's bytes as they
// are (a name, a path or a passphrase need not be UTF-8). false for one
// that cannot cross, which then is not asked for at all.
static bool tls_request(zval *req, zval *opts, smart_str *out)
{
	arr_put_shared(req, "tls", opts);
	return cairo_wire_encode(Z_ARRVAL_P(req), out) == SUCCESS && out->s != NULL && ZSTR_LEN(out->s) <= INT_MAX;
}

// Connects a TLS stream without a fiber: Go dials and handshakes while this
// thread waits.
static void cairo_tls_connect_sync(php_netstream_data_t *sock, php_stream_xport_param *xparam, double timeout, zval *opts)
{
	OWN_VAL(req);
	array_init(val_of(&req));
	add_assoc_stringl(val_of(&req), "address", xparam->inputs.name, xparam->inputs.namelen);
	add_assoc_double(val_of(&req), "timeout", timeout);
	OWN_TEXT(wire);
	OWN_LIBC(char, why);
	int fd = -1;
	if (tls_request(val_of(&req), opts, text_of(&wire))) {
		fd = goDialTLS(text_span_int(&wire), libc_out(why, goDialTLS));
	}
	OWN_VAL(result);
	go_answer(val_of(&result), fd, libc_of(why), "TLS connect failed");
	cairo_connect_result(sock, xparam, val_of(&result));
}

// The crypto method that a TLS transport's name asks for, 0 for the
// context's own.
static int tls_method(int kind)
{
	switch (kind) {
		case SOCK_TLS10: return STREAM_CRYPTO_METHOD_TLSv1_0_CLIENT;
		case SOCK_TLS11: return STREAM_CRYPTO_METHOD_TLSv1_1_CLIENT;
		case SOCK_TLS12: return STREAM_CRYPTO_METHOD_TLSv1_2_CLIENT;
		case SOCK_TLS13: return STREAM_CRYPTO_METHOD_TLSv1_3_CLIENT;
		default: return 0;
	}
}

static int cairo_sock_dial(php_stream *stream, php_netstream_data_t *sock, php_stream_xport_param *xparam, int kind);

// Connects through Go, and gives the context of a TLS stream the peer's
// certificates where it asked for them. Returns as cairo_sock_dial() does.
static int cairo_sock_connect(php_stream *stream, php_netstream_data_t *sock, php_stream_xport_param *xparam, int kind)
{
	int handled = cairo_sock_dial(stream, sock, xparam, kind);
	if (handled && kind >= SOCK_TLS && xparam->outputs.returncode == 0 && sock->socket != -1) {
		cairo_tls_capture(stream, (int)sock->socket);
	}
	return handled;
}

// Connects through Go (Cairo\Internal\Hooks::connect): the name lookup, the
// connect and, for TLS, the handshake run as a Go operation of the fiber with Go's
// resolver and netpoller. Returns 1 when handled (xparam filled in), 0 to let
// PHP connect itself. TLS streams are always handled: PHP only sees a plain
// socket to Go, which encrypts and decrypts.
static int cairo_sock_dial(php_stream *stream, php_netstream_data_t *sock, php_stream_xport_param *xparam, int kind)
{
	if (stream->is_persistent && cairo_persistent_connect(stream, sock, xparam)) {
		return 1;
	}
	int is_tls = kind >= SOCK_TLS;
	if (sock == NULL || sock->socket != -1 || xparam->inputs.name == NULL) {
		return 0;
	}
	double timeout = -1;
	if (xparam->inputs.timeout != NULL) {
		timeout = (double)xparam->inputs.timeout->tv_sec + (double)xparam->inputs.timeout->tv_usec / 1e6;
	}
	OWN_VAL(opts);
	if (is_tls) {
		cairo_tls_options(stream, tls_method(kind), val_of(&opts));
	}
	// Options Go's dialer does not take (a local bind address): let PHP do it.
	if (!is_tls && (!cairo_hook_fiber() || (kind == SOCK_TCP && PHP_STREAM_CONTEXT(stream)
		&& php_stream_context_get_option(PHP_STREAM_CONTEXT(stream), "socket", "bindto") != NULL))) {
		return 0;
	}
	if (!cairo_hook_fiber()) {
		cairo_tls_connect_sync(sock, xparam, timeout, val_of(&opts));
		return 1;
	}
	OWN_ARGS(args, 4);
	ZVAL_STRING(arg(args, 0), is_tls ? "tls" : kind == SOCK_UNIX ? "unix" : "tcp");
	ZVAL_STRINGL(arg(args, 1), xparam->inputs.name, xparam->inputs.namelen);
	ZVAL_DOUBLE(arg(args, 2), timeout);
	if (is_tls) {
		val_share(arg(args, 3), &opts);
	} else {
		array_init(arg(args, 3));
	}
	OWN_VAL(retval);
	bool returned = own_call("Cairo\\Internal\\Hooks::connect", args, &retval);
	if (EG(exception) != NULL) {
		xparam->outputs.returncode = -1;
		return 1;
	}
	if (!returned || Z_TYPE_P(val_of(&retval)) == IS_NULL || Z_TYPE_P(val_of(&retval)) == IS_UNDEF) {
		if (is_tls) {
			// Hooks are off: still TLS through Go, just blocking.
			cairo_tls_connect_sync(sock, xparam, timeout, val_of(&opts));
			return 1;
		}
		return 0;
	}
	cairo_connect_result(sock, xparam, val_of(&retval));
	return 1;
}

// ---- STARTTLS: stream_socket_enable_crypto() on a plain socket ----------
//
// Go handshakes over its own copy of the socket and hands back a socket pair
// end that carries plaintext; dup2() puts it in place of the stream's
// descriptor, so the PHP stream (and its buffers, timeouts and hooks) stays
// the same object. Only client-side TLS is offered; turning TLS off again is
// not supported.

// The method passed to STREAM_XPORT_CRYPTO_OP_SETUP, for the ENABLE call that
// stream_socket_enable_crypto() makes right after it on the same thread.
REQUEST_PTR(php_stream *, crypto_setup_stream);
static __thread int crypto_setup_method;

// The peer's host name, from the stream's "host:port" or "tcp://host:port".
static void crypto_peer_host(php_stream *stream, str_slot *host)
{
	const char *p = stream->orig_path != NULL ? stream->orig_path : "";
	const char *scheme = strstr(p, "://");
	if (scheme != NULL) {
		p = scheme + 3;
	}
	const char *end = *p == '[' ? strchr(p, ']') : NULL;
	if (end != NULL) {
		str_set(host, p + 1, end - p - 1);
		return;
	}
	const char *colon = *p == '[' ? NULL : strrchr(p, ':');
	str_set(host, p, colon != NULL ? (size_t)(colon - p) : strlen(p));
}

static int cairo_sock_enable_crypto(php_stream *stream, php_netstream_data_t *sock, int method)
{
	if (!(method & 1)) {   // the client bit of STREAM_CRYPTO_METHOD_*
		php_error_docref(NULL, E_WARNING, "Cairo supports TLS only as a client");
		return -1;
	}
	OWN_VAL(opts);
	cairo_tls_options(stream, method, val_of(&opts));
	OWN_STR(host);
	crypto_peer_host(stream, str_out(&host));
	double timeout = -1;
	if (sock->timeout.tv_sec != -1) {
		timeout = (double)sock->timeout.tv_sec + (double)sock->timeout.tv_usec / 1e6;
	}
	int fd = sock->socket;
	int fl = fcntl(fd, F_GETFL);
	int fdfl = fcntl(fd, F_GETFD);

	OWN_VAL(answer);
	zval *result = val_of(&answer);
	if (cairo_hook_fiber()) {
		OWN_ARGS(args, 4);
		ZVAL_LONG(arg(args, 0), fd);
		val_set_str_shared(arg(args, 1), str_of(&host));
		ZVAL_DOUBLE(arg(args, 2), timeout);
		val_share(arg(args, 3), &opts);
		if (!own_call("Cairo\\Internal\\Hooks::startTLS", args, &answer)) {
			val_drop(&answer);
		}
	}
	if (EG(exception) == NULL && (Z_TYPE_P(result) == IS_UNDEF || Z_TYPE_P(result) == IS_NULL)) {
		OWN_VAL(req);
		array_init(val_of(&req));
		arr_put_str(val_of(&req), "host", &host);
		add_assoc_double(val_of(&req), "timeout", timeout);
		OWN_TEXT(wire);
		OWN_LIBC(char, why);
		int nfd = -1;
		if (tls_request(val_of(&req), val_of(&opts), text_of(&wire))) {
			nfd = goStartTLS(fd, text_span_int(&wire), libc_out(why, goStartTLS));
		}
		go_answer(result, nfd, libc_of(why), "TLS handshake failed");
	}

	int out = -1;
	if (Z_TYPE_P(result) == IS_LONG && Z_LVAL_P(result) >= 0) {
		int nfd = (int)Z_LVAL_P(result);
		if (dup2(nfd, fd) >= 0) {
			out = 1;
			cairo_tls_capture(stream, fd);
		} else {
			php_error_docref(NULL, E_WARNING, "SSL: could not swap the socket: %s", strerror(errno));
		}
		close(nfd);
	} else if (Z_TYPE_P(result) == IS_STRING) {
		php_error_docref(NULL, E_WARNING, "SSL operation failed: %s", Z_STRVAL_P(result));
	}
	// Go set the shared socket non-blocking; give the stream's descriptor back
	// its own flags.
	if (fl >= 0) {
		fcntl(fd, F_SETFL, fl);
	}
	if (fdfl >= 0) {
		fcntl(fd, F_SETFD, fdfl);
	}
	return out;
}

// Appends bytes to the stream's read buffer, ahead of what the socket gives
// next.
static void cairo_stream_unread(php_stream *stream, const char *buf, size_t n)
{
	if (stream->readpos > 0) {
		buf_move(stream->readbuf, stream->readbuflen, 0, stream->readpos, stream->writepos - stream->readpos);
		stream->writepos -= stream->readpos;
		stream->readpos = 0;
	}
	buf_grow(stream->readbuf, stream->readbuflen, stream->writepos + n, stream->is_persistent);
	buf_write(stream->readbuf, stream->readbuflen, stream->writepos, buf, n);
	stream->writepos += n;
}

// stream_socket_enable_crypto($s, false): Go sends what PHP wrote and a
// close_notify, and passes on what the peer sent up to its close_notify;
// that is read from the old descriptor into the stream's buffer, and the
// plain connection takes the descriptor's place.
static int cairo_sock_disable_crypto(php_stream *stream, php_netstream_data_t *sock)
{
	double timeout = -1;
	if (sock->timeout.tv_sec != -1) {
		timeout = (double)sock->timeout.tv_sec + (double)sock->timeout.tv_usec / 1e6;
	}
	int fd = sock->socket;
	int fl = fcntl(fd, F_GETFL);
	int fdfl = fcntl(fd, F_GETFD);

	OWN_VAL(answer);
	zval *result = val_of(&answer);
	if (cairo_hook_fiber()) {
		OWN_ARGS(args, 2);
		ZVAL_LONG(arg(args, 0), fd);
		ZVAL_DOUBLE(arg(args, 1), timeout);
		if (!own_call("Cairo\\Internal\\Hooks::stopTLS", args, &answer)) {
			val_drop(&answer);
		}
	}
	if (EG(exception) == NULL && (Z_TYPE_P(result) == IS_UNDEF || Z_TYPE_P(result) == IS_NULL)) {
		OWN_LIBC(char, why);
		int nfd = goStopTLS(fd, timeout, libc_out(why, goStopTLS));
		go_answer(result, nfd, libc_of(why), "TLS shutdown failed");
	}

	int out = -1;
	if (Z_TYPE_P(result) == IS_LONG && Z_LVAL_P(result) >= 0) {
		int nfd = (int)Z_LVAL_P(result);
		// Go has closed its end of the pair: read what it left until EOF.
		fcntl(fd, F_SETFL, (fl >= 0 ? fl : 0) | O_NONBLOCK);
		char buf[8192];
		for (;;) {
			ssize_t n = read(fd, buf, sizeof(buf));
			if (n > 0) {
				cairo_stream_unread(stream, buf, (size_t)n);
				continue;
			}
			if (n < 0 && errno == EINTR) {
				continue;
			}
			break;
		}
		if (dup2(nfd, fd) >= 0) {
			out = 1;
		} else {
			php_error_docref(NULL, E_WARNING, "SSL: could not swap the socket: %s", strerror(errno));
		}
		close(nfd);
	} else if (Z_TYPE_P(result) == IS_STRING) {
		php_error_docref(NULL, E_WARNING, "SSL: could not turn TLS off: %s", Z_STRVAL_P(result));
	}
	if (fl >= 0) {
		fcntl(fd, F_SETFL, fl);
	}
	if (fdfl >= 0) {
		fcntl(fd, F_SETFD, fdfl);
	}
	return out;
}

// The kind of a stream with the hooked ops.
static int kind_of(const php_stream *stream)
{
	for (int i = 0; i < CAIRO_MAX_SOCK_OPS; i++) {
		if (&sock_ops_hooked[i] == stream->ops) {
			return sock_ops_kind[i];
		}
	}
	return SOCK_TCP;
}

// A connect that PHP asks of the stream. Returns 1 when it was made here
// (xparam filled in) and 0 to let PHP connect itself, which is for a plain
// socket alone: one whose connect was asked for with
// STREAM_CLIENT_ASYNC_CONNECT, which waits for nothing, and what
// cairo_sock_dial() leaves to PHP. A TLS stream is a plain socket to Go, so
// PHP's own connect would leave it in clear text: each of its connects is
// Go's, with that flag too (ext/openssl handshakes after either), and one
// that Go cannot make has failed.
static int cairo_sock_xport_connect(php_stream *stream, php_stream_xport_param *xparam)
{
	int kind = kind_of(stream);
	if (kind < SOCK_TLS && xparam->op == STREAM_XPORT_OP_CONNECT_ASYNC) {
		return 0;
	}
	if (cairo_sock_connect(stream, (php_netstream_data_t *)stream->abstract, xparam, kind)) {
		return 1;
	}
	if (kind < SOCK_TLS) {
		return 0;
	}
	xparam->outputs.returncode = -1;
	if (xparam->want_errortext) {
		str_set_lit(&xparam->outputs.error_text, "this stream cannot be connected over TLS");
	}
	return 1;
}

// PHP's own bind or connect. PHP tells a Unix socket from the others by the
// stream's table of ops, so the stream has PHP's own table meanwhile.
static int own_xport(php_stream *stream, const php_stream_ops *orig, php_stream_xport_param *xparam)
{
	const php_stream_ops *hooked = stream->ops;
	stream->ops = orig;
	int r = orig->set_option(stream, PHP_STREAM_OPTION_XPORT_API, 0, xparam);
	stream->ops = hooked;
	return r;
}

static int cairo_sock_set_option(php_stream *stream, int option, int value, void *ptrparam)
{
	const php_stream_ops *orig = find_orig_ops(stream->ops);
	if (option == PHP_STREAM_OPTION_CRYPTO_API && ptrparam != NULL) {
		php_stream_xport_crypto_param *cp = (php_stream_xport_crypto_param *)ptrparam;
		php_netstream_data_t *sock = (php_netstream_data_t *)stream->abstract;
		if (cp->op == STREAM_XPORT_CRYPTO_OP_SETUP) {
			crypto_setup_stream = stream;
			crypto_setup_method = (int)cp->inputs.method;
			cp->outputs.returncode = 0;
			return PHP_STREAM_OPTION_RETURN_OK;
		}
		if (!cp->inputs.activate) {
			if (sock == NULL || sock->socket == -1) {
				cp->outputs.returncode = -1;
				return PHP_STREAM_OPTION_RETURN_OK;
			}
			crypto_setup_stream = NULL;
			cp->outputs.returncode = cairo_sock_disable_crypto(stream, sock);
			return PHP_STREAM_OPTION_RETURN_OK;
		}
		if (crypto_setup_stream != stream || sock == NULL || sock->socket == -1) {
			php_error_docref(NULL, E_WARNING, "SSL/TLS was not set up on this stream");
			cp->outputs.returncode = -1;
			return PHP_STREAM_OPTION_RETURN_OK;
		}
		crypto_setup_stream = NULL;
		cp->outputs.returncode = cairo_sock_enable_crypto(stream, sock, crypto_setup_method);
		return PHP_STREAM_OPTION_RETURN_OK;
	}
	if (option == PHP_STREAM_OPTION_XPORT_API && ptrparam != NULL) {
		php_stream_xport_param *xparam = (php_stream_xport_param *)ptrparam;
		if ((xparam->op == STREAM_XPORT_OP_CONNECT || xparam->op == STREAM_XPORT_OP_CONNECT_ASYNC)
			&& cairo_sock_xport_connect(stream, xparam)) {
			return PHP_STREAM_OPTION_RETURN_OK;
		}
		if (xparam->op == STREAM_XPORT_OP_BIND || xparam->op == STREAM_XPORT_OP_CONNECT || xparam->op == STREAM_XPORT_OP_CONNECT_ASYNC) {
			return own_xport(stream, orig, xparam);
		}
	}
	// PHP asks before it hands a persistent stream to a request that opens
	// its id, and frees one that is dead: not under a fiber that waits in it.
	if (option == PHP_STREAM_OPTION_CHECK_LIVENESS && stream->is_persistent && cairo_persistent_busy(stream)) {
		return PHP_STREAM_OPTION_RETURN_OK;
	}
	return orig->set_option(stream, option, value, ptrparam);
}

// A read or a write is tried first, without waiting, and the fiber waits only
// for a socket that is not ready: a query to a database is then a send, a
// receive that finds nothing, the wait and the receive, where asking the
// kernel first cost a poll before each of the three.
static int cairo_not_ready(void)
{
	return errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR;
}

// cairo_wait_fd() on a persistent stream, which is busy meanwhile. What says
// so is on this fiber's stack, and a fatal error on the way has PHP free the
// stack while code of the app still runs: the stream is let go of first.
static int wait_busy(php_stream *stream, php_netstream_data_t *sock, int write)
{
	cairo_persistent_wait busy;
	int r = 0;
	cairo_persistent_enter(&busy, stream);
	zend_try {
		r = cairo_wait_fd(sock, write);
	} zend_catch {
		cairo_persistent_leave(&busy);
		zend_bailout();
	} zend_end_try();
	cairo_persistent_leave(&busy);
	// The fiber came back in a new turn, in the middle of what it does on
	// the stream (an answer read in pieces): it keeps that turn until it
	// waits again, so no slice ends before its next read or write.
	cairo_fiber_keeps_turn();
	return r;
}

// Whether a read or a write goes on to try again after its wait (1), or
// is over: the stream's time is up (-1), the request's is, with its
// exception thrown (-2), another fiber closes the stream (-3), which
// waits until this one is out of it (close() in nonblock_calls.c), or
// another fiber waits on the socket and this wait was refused (-4). 0: the
// runtime declined, and PHP's own call blocks.
//
// The exception of -2 leaves a question without its answer, or half a
// message sent, in the middle of code that was written for PHP and expects
// neither (a Redis client): the connection is cut and what the stream had
// read ahead is dropped, so that client's next command fails instead of
// reading this one's answer. A read that is to give up and go on has the
// stream's own timeout (stream_set_timeout()).
static int cairo_sock_waited(php_stream *stream, php_netstream_data_t *sock, int write)
{
	int r = stream->is_persistent ? wait_busy(stream, sock, write) : cairo_wait_fd(sock, write);
	if (r == -1) {
		sock->timeout_event = 1;
	} else if (r == -2) {
		cairo_hook_cut((int)sock->socket);
		stream->writepos = stream->readpos;
		stream->eof = 1;
	}
	return r;
}

// A fiber that is woken for a socket may find that another fiber of the
// thread was faster, so it tries again and waits again: PHP's own read and
// write would wait for the socket with the whole thread.
static ssize_t cairo_sock_read(php_stream *stream, char *buf, size_t count)
{
	const php_stream_ops *orig = find_orig_ops(stream->ops);
	php_netstream_data_t *sock = (php_netstream_data_t *)stream->abstract;
	if (stream->is_persistent && cairo_persistent_refused(stream)) {
		return -1;
	}
	if (sock != NULL && sock->socket != -1 && sock->is_blocked && !stream->has_buffered_data
		&& !(sock->timeout.tv_sec == 0 && sock->timeout.tv_usec == 0)) {
		for (;;) {
			ssize_t n = recv(sock->socket, buf, count, MSG_DONTWAIT);
			if (n > 0) {
				sock->timeout_event = 0;
				php_stream_notify_progress_increment(PHP_STREAM_CONTEXT(stream), n, 0);
				return n;
			}
			// The end of the stream and an error are PHP's own read's to report.
			if (n == 0 || !cairo_not_ready()) {
				break;
			}
			int r = cairo_sock_waited(stream, sock, 0);
			if (r == -3) {
				stream->eof = 1;
				return 0;
			}
			if (r < 0) {
				return -1;
			}
			if (r == 0) {
				break;
			}
		}
	}
	return orig->read(stream, buf, count);
}

static ssize_t cairo_sock_write(php_stream *stream, const char *buf, size_t count)
{
	const php_stream_ops *orig = find_orig_ops(stream->ops);
	php_netstream_data_t *sock = (php_netstream_data_t *)stream->abstract;
	if (stream->is_persistent && cairo_persistent_refused(stream)) {
		return -1;
	}
	if (sock != NULL && sock->socket != -1 && sock->is_blocked) {
		for (;;) {
			ssize_t n = send(sock->socket, buf, count, MSG_DONTWAIT);
			if (n > 0) {
				php_stream_notify_progress_increment(PHP_STREAM_CONTEXT(stream), n, 0);
				return n;
			}
			// A failed send is sent again by PHP's own write, which reports it.
			if (n == 0 || !cairo_not_ready()) {
				break;
			}
			int r = cairo_sock_waited(stream, sock, 1);
			if (r < 0) {
				return -1;
			}
			if (r == 0) {
				break;
			}
		}
	}
	return orig->write(stream, buf, count);
}

#ifdef PHP_STREAM_AS_FD_FOR_COPY
// From PHP 8.6 on a copy (copy(), stream_copy_to_stream()) takes the
// stream's socket and has the kernel move the bytes, with waits that are the
// thread's and past the read and the write above. Without the socket PHP
// copies with those two, as it did before.
static int cairo_sock_cast(php_stream *stream, int castas, void **ret)
{
	return castas == PHP_STREAM_AS_FD_FOR_COPY ? FAILURE : find_orig_ops(stream->ops)->cast(stream, castas, ret);
}
#endif

// The hooked copy of a socket ops table, made the first time a stream with
// that table is created. The table only grows, under a mutex.
static pthread_mutex_t sock_ops_mu = PTHREAD_MUTEX_INITIALIZER;

static const php_stream_ops *hooked_ops_for(const php_stream_ops *ops, int kind)
{
	const php_stream_ops *out = NULL;
	pthread_mutex_lock(&sock_ops_mu);
	for (int i = 0; i < sock_ops_count; i++) {
		if (sock_ops_orig[i] == ops && sock_ops_kind[i] == kind) {
			out = &sock_ops_hooked[i];
			break;
		}
	}
	if (out == NULL && sock_ops_count < CAIRO_MAX_SOCK_OPS && ops->read != NULL && ops->write != NULL) {
		int i = sock_ops_count;
		sock_ops_orig[i] = ops;
		sock_ops_hooked[i] = *ops;
		sock_ops_hooked[i].read = cairo_sock_read;
		sock_ops_hooked[i].write = cairo_sock_write;
		if (ops->set_option != NULL) {
			sock_ops_hooked[i].set_option = cairo_sock_set_option;
		}
#ifdef PHP_STREAM_AS_FD_FOR_COPY
		if (ops->cast != NULL) {
			sock_ops_hooked[i].cast = cairo_sock_cast;
		}
#endif
		sock_ops_kind[i] = kind;
		sock_ops_count++;
		out = &sock_ops_hooked[i];
	}
	pthread_mutex_unlock(&sock_ops_mu);
	return out;
}

static int sock_kind(const char *proto, size_t protolen)
{
	static const struct { const char *name; int kind; } names[] = {
		{"tcp", SOCK_TCP}, {"unix", SOCK_UNIX}, {"ssl", SOCK_TLS}, {"tls", SOCK_TLS},
		{"tlsv1.0", SOCK_TLS10}, {"tlsv1.1", SOCK_TLS11}, {"tlsv1.2", SOCK_TLS12}, {"tlsv1.3", SOCK_TLS13},
	};
	for (size_t i = 0; i < sizeof(names) / sizeof(names[0]); i++) {
		if (strlen(names[i].name) == protolen && strncasecmp(proto, names[i].name, protolen) == 0) {
			return names[i].kind;
		}
	}
	return SOCK_TCP;
}

// ext/openssl's own factories, when PHP has it: used outside Cairo fibers.
static php_stream_transport_factory tls_factory_orig[SOCK_KINDS];

static php_stream *cairo_socket_make(const char *proto, size_t protolen,
		const char *resourcename, size_t resourcenamelen,
		const char *persistent_id, int options, int flags,
		struct timeval *timeout,
		php_stream_context *context STREAMS_DC)
{
	int kind = sock_kind(proto, protolen);
	// A TLS server is ext/openssl's, in a fiber too: Go's TLS here is a
	// client's, and the plain socket below would listen in clear text.
	int serves = kind >= SOCK_TLS && (flags & STREAM_XPORT_SERVER);
	if (kind >= SOCK_TLS && tls_factory_orig[kind] != NULL && (serves || !cairo_hook_fiber())) {
		return tls_factory_orig[kind](proto, protolen, resourcename, resourcenamelen,
			persistent_id, options, flags, timeout, context STREAMS_REL_CC);
	}
	if (serves) {
		php_error_docref(NULL, E_WARNING, "a %.*s:// server needs PHP's openssl extension, which this PHP was built without",
			(int)protolen, proto);
		return NULL;
	}
	// TLS streams start as plain TCP sockets; connecting goes through Go.
	php_stream *stream = php_stream_generic_socket_factory(kind >= SOCK_TLS ? "tcp" : proto, kind >= SOCK_TLS ? 3 : protolen,
		resourcename, resourcenamelen, persistent_id, options, flags, timeout, context STREAMS_REL_CC);
	if (stream != NULL) {
		const php_stream_ops *hooked = hooked_ops_for(stream->ops, kind);
		if (hooked != NULL) {
			stream->ops = hooked;
		} else if (kind >= SOCK_TLS) {
			// Without the hooked ops it is the plain socket it was made as.
			php_error_docref(NULL, E_WARNING, "a %.*s:// stream could not be made", (int)protolen, proto);
			if (persistent_id != NULL) {
				php_stream_pclose(stream);
			} else {
				php_stream_close(stream);
			}
			return NULL;
		}
	}
	return stream;
}

// A persistent stream that a fiber connects is made with its connection
// (persistent_stream.c): PHP's list never has it half made.
static php_stream *cairo_socket_factory(const char *proto, size_t protolen,
		const char *resourcename, size_t resourcenamelen,
		const char *persistent_id, int options, int flags,
		struct timeval *timeout,
		php_stream_context *context STREAMS_DC)
{
	// The connects that park the fiber (cairo_sock_xport_connect()): all but
	// a plain socket's that was asked for with STREAM_CLIENT_ASYNC_CONNECT.
	int connects = flags & (STREAM_XPORT_CONNECT | STREAM_XPORT_CONNECT_ASYNC);
	bool parks = connects == STREAM_XPORT_CONNECT || (connects != 0 && sock_kind(proto, protolen) >= SOCK_TLS);
	if (persistent_id != NULL && cairo_hook_fiber() && !(flags & STREAM_XPORT_SERVER) && parks) {
		cairo_xport_args args = {proto, protolen, resourcename, resourcenamelen, persistent_id, options, flags, timeout, context};
		return cairo_persistent_connected(cairo_socket_make, &args STREAMS_REL_CC);
	}
	return cairo_socket_make(proto, protolen, resourcename, resourcenamelen,
		persistent_id, options, flags, timeout, context STREAMS_REL_CC);
}

static void cairo_hook_sockets(void)
{
	php_stream_xport_register("tcp", cairo_socket_factory);
	php_stream_xport_register("unix", cairo_socket_factory);

	// TLS through Go: works without ext/openssl, and suspends only the fiber.
	static const char *tls_names[] = {"ssl", "tls", "tlsv1.0", "tlsv1.1", "tlsv1.2", "tlsv1.3"};
	HashTable *xports = php_stream_xport_get_hash();
	for (size_t i = 0; i < sizeof(tls_names) / sizeof(tls_names[0]); i++) {
		int kind = sock_kind(tls_names[i], strlen(tls_names[i]));
		php_stream_transport_factory orig = zend_hash_str_find_ptr(xports, tls_names[i], strlen(tls_names[i]));
		if (orig != NULL && tls_factory_orig[kind] == NULL) {
			tls_factory_orig[kind] = orig;
		}
		php_stream_xport_register(tls_names[i], cairo_socket_factory);
	}
	// Without ext/openssl PHP has no https:// wrapper; PHP's http wrapper
	// works over Cairo's ssl:// transport.
	if (zend_hash_str_find(php_stream_get_url_stream_wrappers_hash_global(), "https", 5) == NULL) {
		php_register_url_stream_wrapper("https", &php_stream_http_wrapper);
	}
}

const cairo_extension cairo_socket_hooks = {
	.startup = cairo_hook_sockets,
	.stacks_freed = cairo_persistent_stacks_freed,
};
