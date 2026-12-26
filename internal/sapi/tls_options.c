// The "ssl" options of a stream's context, for the TLS that Go does.
//
// ext/openssl reads its options one by one and ignores the rest. Here each
// option of PHP's own list (ext/openssl/xp_ssl.c) is one of three things:
// passed on to Go, which follows it; of no effect on a client's handshake
// in Go (a server's option, a choice of ciphers that Go makes itself, what
// PHP writes into the context); or refused, which fails the handshake. An
// option that asks for a check of the peer must not be dropped without a
// word, and a name outside the list is one that a newer PHP may have given
// such a meaning.

#include <stdlib.h>
#include <string.h>
#include <php.h>
#include "tls_options.h"
#include "go_paths.h"
#include "_cgo_export.h"
#include "own.h"

// unsafe: returns a C.CString() for its caller to free, or NULL (hookops.go).
MAKES_LIBC(goTLSPeerCerts);

enum { OPT_UNKNOWN, OPT_BOOL, OPT_STRING, OPT_LONG, OPT_PIN, OPT_CAPTURE, OPT_LEVEL, OPT_NO_EFFECT };

static const struct {
	const char *name;
	int how;
} options[] = {
	{"verify_peer", OPT_BOOL}, {"verify_peer_name", OPT_BOOL}, {"allow_self_signed", OPT_BOOL},
	{"SNI_enabled", OPT_BOOL},
	{"peer_name", OPT_STRING}, {"cafile", OPT_STRING}, {"capath", OPT_STRING},
	{"local_cert", OPT_STRING}, {"local_pk", OPT_STRING}, {"passphrase", OPT_STRING},
	{"SNI_server_name", OPT_STRING}, {"alpn_protocols", OPT_STRING},
	{"verify_depth", OPT_LONG}, {"min_proto_version", OPT_LONG}, {"max_proto_version", OPT_LONG},
	{"peer_fingerprint", OPT_PIN},
	{"capture_peer_cert", OPT_CAPTURE}, {"capture_peer_cert_chain", OPT_CAPTURE},
	{"security_level", OPT_LEVEL},
	{"crypto_method", OPT_NO_EFFECT}, // read below, for the transports that take it
	// No option of ext/openssl's, which ignores it: Predis sets it beside the
	// method it passes to stream_socket_enable_crypto(), which is what counts.
	{"crypto_type", OPT_NO_EFFECT},
	// Go chooses the ciphers of a version itself, all of them safe ones,
	// never compresses, resumes no session and sends no early data.
	{"ciphers", OPT_NO_EFFECT}, {"disable_compression", OPT_NO_EFFECT},
	{"no_ticket", OPT_NO_EFFECT}, {"num_tickets", OPT_NO_EFFECT}, {"session_cache", OPT_NO_EFFECT},
	{"session_cache_size", OPT_NO_EFFECT}, {"session_timeout", OPT_NO_EFFECT},
	{"session_data", OPT_NO_EFFECT}, {"session_stream", OPT_NO_EFFECT}, {"session_new_cb", OPT_NO_EFFECT},
	{"early_data", OPT_NO_EFFECT}, {"early_data_cb", OPT_NO_EFFECT}, {"max_early_data", OPT_NO_EFFECT},
	// A server's.
	{"SNI_server_certs", OPT_NO_EFFECT}, {"dh_param", OPT_NO_EFFECT}, {"ecdh_curve", OPT_NO_EFFECT},
	{"honor_cipher_order", OPT_NO_EFFECT}, {"single_dh_use", OPT_NO_EFFECT}, {"single_ecdh_use", OPT_NO_EFFECT},
	{"rsa_key_size", OPT_NO_EFFECT}, {"session_id_context", OPT_NO_EFFECT}, {"session_get_cb", OPT_NO_EFFECT},
	{"session_remove_cb", OPT_NO_EFFECT}, {"psk_server_cb", OPT_NO_EFFECT},
	{"reneg_limit", OPT_NO_EFFECT}, {"reneg_window", OPT_NO_EFFECT}, {"reneg_limit_callback", OPT_NO_EFFECT},
	// What PHP writes into the context after a handshake.
	{"peer_certificate", OPT_NO_EFFECT}, {"peer_certificate_chain", OPT_NO_EFFECT},
	// From before PHP 5.6 and 7.0, which PHP reads no more: libraries still set them.
	{"CN_match", OPT_NO_EFFECT}, {"capture_session_meta", OPT_NO_EFFECT},
};

static int how_of(const zend_string *name)
{
	for (size_t i = 0; i < sizeof(options) / sizeof(options[0]); i++) {
		if (strlen(options[i].name) == ZSTR_LEN(name) && memcmp(options[i].name, ZSTR_VAL(name), ZSTR_LEN(name)) == 0) {
			return options[i].how;
		}
	}
	return OPT_UNKNOWN;
}

static void refuse(zval *out, zend_string *name)
{
	if (zend_hash_str_find(Z_ARRVAL_P(out), "unsupported", sizeof("unsupported") - 1) == NULL) {
		OWN_STR(refused);
		str_share(&refused, name);
		arr_put_str(out, "unsupported", &refused);
	}
}

// The certificates are OpenSSLCertificate objects, which only ext/openssl
// makes.
static bool can_capture(void)
{
	return zend_hash_str_exists(EG(function_table), "openssl_x509_read", sizeof("openssl_x509_read") - 1);
}

// The authorities of php.ini (openssl.cafile, openssl.capath) where the
// context names none, each on its own, as ext/openssl takes them.
static void ini_roots(zval *out)
{
	// Not const: PHP before 8.3 takes a setting's name as a char *.
	static char *const names[][2] = {{"cafile", "openssl.cafile"}, {"capath", "openssl.capath"}};
	for (size_t i = 0; i < sizeof(names) / sizeof(names[0]); i++) {
		if (zend_hash_str_exists(Z_ARRVAL_P(out), names[i][0], strlen(names[i][0]))) {
			continue;
		}
		const char *value = zend_ini_string(names[i][1], strlen(names[i][1]), 0);
		if (value != NULL && value[0] != '\0') {
			add_assoc_string(out, names[i][0], value);
		}
	}
}

// peer_fingerprint: a digest, or digests by their algorithm, as ext/openssl
// takes it. The strings are copied and nothing else goes: what the options
// hold for Go is then bools, numbers and strings alone, which cross as they
// are and run no code of the app on the way. Any other value is false,
// which Go refuses.
static void add_pin(zval *out, const zend_string *name, zval *val)
{
	OWN_VAL(pins);
	ZVAL_FALSE(val_of(&pins));
	if (Z_TYPE_P(val) == IS_STRING) {
		val_set_str_shared(&pins, Z_STR_P(val));
	} else if (Z_TYPE_P(val) == IS_ARRAY) {
		zend_string *algo;
		zval *digest;
		array_init(val_of(&pins));
		ZEND_HASH_FOREACH_STR_KEY_VAL(Z_ARRVAL_P(val), algo, digest) {
			ZVAL_DEREF(digest);
			if (algo == NULL || Z_TYPE_P(digest) != IS_STRING) {
				val_drop(&pins);
				ZVAL_FALSE(val_of(&pins));
				break;
			}
			OWN_STR(copy);
			str_share(&copy, Z_STR_P(digest));
			arr_put_str_key(val_of(&pins), ZSTR_VAL(algo), ZSTR_LEN(algo), &copy);
		} ZEND_HASH_FOREACH_END();
	}
	arr_put_key(out, ZSTR_VAL(name), ZSTR_LEN(name), &pins);
}

// The options of the context itself, as Go has them.
static void context_options(php_stream *stream, int method, zval *out)
{
	array_init(out);
	add_assoc_bool(out, "verify_peer", 1);
	add_assoc_bool(out, "verify_peer_name", 1);
	php_stream_context *ctx = PHP_STREAM_CONTEXT(stream);
	zval *group = ctx != NULL && Z_TYPE(ctx->options) == IS_ARRAY
		? zend_hash_str_find(Z_ARRVAL(ctx->options), "ssl", sizeof("ssl") - 1) : NULL;
	if (group != NULL) {
		ZVAL_DEREF(group);
	}
	if (group == NULL || Z_TYPE_P(group) != IS_ARRAY) {
		add_assoc_long(out, "method", method != 0 ? method : STREAM_CRYPTO_METHOD_TLS_ANY_CLIENT);
		return;
	}
	// Held while it is read: a value that becomes a number can warn, which
	// runs the app's error handler, and a handler that writes the context
	// then writes a copy of its own. The options are those the context had
	// when the connect began, and nothing reads group after this line.
	OWN_VAL(held);
	val_share(&held, group);
	HashTable *ssl = Z_ARRVAL_P(val_of(&held));
	zend_string *name;
	zval *val;
	if (method == 0) {
		val = zend_hash_str_find(ssl, "crypto_method", sizeof("crypto_method") - 1);
		method = val != NULL && Z_TYPE_P(val) != IS_NULL ? (int)zval_get_long(val) : STREAM_CRYPTO_METHOD_TLS_ANY_CLIENT;
	}
	add_assoc_long(out, "method", method);
	ZEND_HASH_FOREACH_STR_KEY_VAL(ssl, name, val) {
		ZVAL_DEREF(val);
		if (name == NULL || Z_TYPE_P(val) == IS_NULL) {
			continue; // null is an option that is not set
		}
		switch (how_of(name)) {
			case OPT_BOOL:
				add_assoc_bool_ex(out, ZSTR_VAL(name), ZSTR_LEN(name), zend_is_true(val));
				break;
			case OPT_STRING:
				if (Z_TYPE_P(val) == IS_ARRAY || Z_TYPE_P(val) == IS_OBJECT) {
					refuse(out, name);
				} else {
					OWN_STR(text);
					str_set_from(&text, val);
					arr_put_str_key(out, ZSTR_VAL(name), ZSTR_LEN(name), &text);
				}
				break;
			case OPT_LONG:
				add_assoc_long_ex(out, ZSTR_VAL(name), ZSTR_LEN(name), zval_get_long(val));
				break;
			case OPT_PIN:
				add_pin(out, name, val);
				break;
			case OPT_CAPTURE:
				if (zend_is_true(val) && !can_capture()) {
					refuse(out, name);
				}
				break;
			case OPT_LEVEL:
				// Go holds to OpenSSL's level 1 and promises no higher one.
				if (zval_get_long(val) > 1) {
					refuse(out, name);
				}
				break;
			case OPT_NO_EFFECT:
				break;
			default:
				refuse(out, name);
		}
	} ZEND_HASH_FOREACH_END();
}

void cairo_tls_options(php_stream *stream, int method, zval *out)
{
	context_options(stream, method, out);
	ini_roots(out);
	// Last, so php.ini's authorities are named as the context's are. It
	// warns of a name outside open_basedir, as a stream of PHP's does.
	cairo_tls_paths(out, true);
}

static bool wants(php_stream_context *ctx, const char *option)
{
	zval *val = php_stream_context_get_option(ctx, "ssl", option);
	return val != NULL && zend_is_true(val);
}

#define PEM_BEGIN "-----BEGIN CERTIFICATE-----"
#define PEM_END "-----END CERTIFICATE-----"

void cairo_tls_capture(php_stream *stream, int fd)
{
	php_stream_context *ctx = PHP_STREAM_CONTEXT(stream);
	if (ctx == NULL) {
		return;
	}
	bool leaf = wants(ctx, "capture_peer_cert"), all = wants(ctx, "capture_peer_cert_chain");
	if ((!leaf && !all) || !can_capture()) {
		return;
	}
	OWN_LIBC(char, pem);
	libc_new(pem, goTLSPeerCerts, fd); // the peer's chain, its own certificate first
	if (libc_of(pem) == NULL) {
		return;
	}
	OWN_VAL(chain);
	array_init(val_of(&chain));
	for (const char *p = libc_of(pem), *end; (p = strstr(p, PEM_BEGIN)) != NULL && (end = strstr(p, PEM_END)) != NULL; p = end) {
		end += sizeof(PEM_END) - 1;
		OWN_ARGS(text, 1);
		ZVAL_STRINGL(arg(text, 0), p, end - p);
		OWN_VAL(cert);
		own_call("openssl_x509_read", text, &cert);
		if (Z_TYPE_P(val_of(&cert)) == IS_OBJECT) {
			arr_push(val_of(&chain), &cert);
		}
	}
	zval *first = zend_hash_index_find(Z_ARRVAL_P(val_of(&chain)), 0);
	if (leaf && first != NULL) {
		php_stream_context_set_option(ctx, "ssl", "peer_certificate", first);
	}
	if (all) {
		php_stream_context_set_option(ctx, "ssl", "peer_certificate_chain", val_of(&chain));
	}
}
