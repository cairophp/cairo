#ifndef CAIRO_WIRE_H
#define CAIRO_WIRE_H

#include <php.h>
#include <zend_smart_str.h>

// The tags of internal/wire's values. Keep in sync with internal/wire/wire.go.
enum {
	TAG_NULL = 0, TAG_FALSE, TAG_TRUE, TAG_INT, TAG_FLOAT, TAG_STRING, TAG_LIST, TAG_MAP, TAG_JSON
};

// Decodes one internal/wire value filling all of buf into out. Returns
// SUCCESS, or FAILURE (out is then null) for a malformed buffer.
int cairo_wire_decode(const char *buf, size_t len, zval *out);

// The same for an event, which is decoded where a fatal error ends more
// than the event's own request: in the thread's loop, where it ends every
// request the thread has, or between two PHP requests, where it ends the
// process. So an event that takes the thread past its memory_limit is no
// fatal error: the limit is off while it is decoded, and one that does not
// fit is freed again, CAIRO_WIRE_NO_ROOM returned and out null.
#define CAIRO_WIRE_NO_ROOM (-2)
int cairo_wire_decode_event(const char *buf, size_t len, zval *out);

// Finds the integer under key in an encoded map without decoding it, among
// the entries before the map's first list or map. FAILURE when it is not
// there. For the event that did not decode: whose it was.
int cairo_wire_find_int(const char *buf, size_t len, const char *key, int64_t *out);

// Appends the arguments of a Go operation to out as one internal/wire value,
// which wire.Unmarshal reads in Go. Returns FAILURE, with an exception
// pending, for what cannot cross: a resource, a string of 4 GB, an object
// that PHP's json extension refuses, or nesting deeper than the decoder
// allows. The caller frees out either way.
int cairo_wire_encode(HashTable *args, smart_str *out);

// The same for one value of any type that can cross.
int cairo_wire_encode_value(zval *value, smart_str *out);

// The same for a value inside a map that the caller writes itself: one
// level down, so what is nested too deep is the same as for the value in
// an array that cairo_wire_encode() takes.
int cairo_wire_encode_member(zval *value, smart_str *out);

// PHP's json_encode() for what Cairo itself sends as JSON text: json_last_error()
// reads afterwards what it read before, where PHP's own encoder writes it at
// every call. FAILURE as PHP's, with what was encoded until then in out.
int cairo_json_encode(smart_str *out, zval *value, int options);

#endif
