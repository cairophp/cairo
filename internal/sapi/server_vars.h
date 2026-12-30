#ifndef CAIRO_SERVER_VARS_H
#define CAIRO_SERVER_VARS_H

#include <stddef.h>

#include <php.h>

#include "extension.h"

// $_SERVER as PHP-FPM has it, from a request's event (internal/wire,
// decoded): for a script that is served in C (plain_request.c) and for the
// superglobals that Cairo's PHP builds (cairo_server_vars(), called by
// Superglobals::build()).

// The value under key of an event, or of a part of one; NULL without it.
zval *cairo_event_field(HashTable *ht, const char *key);

// The string under key, NUL-terminated, or "" (len 0).
const char *cairo_event_str(HashTable *ht, const char *key, size_t *len);

// One entry of the array.
void cairo_server_var(zval *arr, const char *key, const char *val, size_t len);

// An entry whose value is a, then sep and b when there is a b.
void cairo_server_var_joined(zval *arr, const char *key, const char *a, size_t an, const char *sep, const char *b, size_t bn);

// The request line and what it names: REQUEST_METHOD to SERVER_PROTOCOL. A
// PATH_INFO that is NULL is no entry.
void cairo_server_vars_line(zval *arr, HashTable *event, const char *script_name, size_t name_len, const char *path_info, size_t info_len);

// HTTPS, and only for TLS, as under PHP-FPM: isset() is how much code asks
// for it. Says whether the request came over TLS.
bool cairo_server_vars_tls(zval *arr, HashTable *event);

// Who asks and what for: REMOTE_ADDR, REMOTE_PORT, SERVER_NAME, HTTP_HOST
// and the request's headers.
void cairo_server_vars_peer(zval *arr, HashTable *event);

extern const cairo_extension cairo_server_vars_extension;

#endif
