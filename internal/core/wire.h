#ifndef CAIRO_WIRE_H
#define CAIRO_WIRE_H

#include <php.h>
#include <zend_smart_str.h>

// The tags of internal/wire's values. Keep in sync with internal/wire/wire.go.
enum {
	TAG_NULL = 0, TAG_FALSE, TAG_TRUE, TAG_INT, TAG_FLOAT, TAG_STRING, TAG_LIST, TAG_MAP, TAG_JSON,
	TAG_RECORD
};

// Once, as PHP starts: the strings of the keys that events have.
void cairo_wire_startup(void);

// Decodes one internal/wire value filling all of buf into out. Returns
// SUCCESS, or FAILURE (out is then null) for a malformed buffer.
int cairo_wire_decode(const char *buf, size_t len, zval *out);

// The same for bytes in C memory of the caller's, which a fatal error on the
// way (the value does not fit in the thread's memory) would leave behind:
// CAIRO_WIRE_FATAL is returned for it, and the caller has the error go on
// (zend_bailout()) once the bytes' owner has let go of them.
#define CAIRO_WIRE_FATAL (-3)
int cairo_wire_decode_held(const char *buf, size_t len, zval *out);

// The same for an event, which is decoded where a fatal error ends more
// than the event's own request: in the thread's loop, where it ends every
// request the thread has, or between two PHP requests, where it ends the
// process. So an event that takes the thread past its memory_limit is no
// fatal error: the limit is off while it is decoded, and one that does not
// fit is freed again, CAIRO_WIRE_NO_ROOM returned and out null. The bytes of
// the string that the event ends in can be elsewhere: tn at tail, or none
// (tail is NULL).
#define CAIRO_WIRE_NO_ROOM (-2)
int cairo_wire_decode_event(const char *buf, size_t len, const char *tail, size_t tn, zval *out);

// A request's headers as Go packs them in its event ("head"): a map of lists
// of strings, read from its bytes with no array in between. The names and the
// values are the bytes' own, not NUL-terminated.
typedef struct {
	const char *p, *end;
	uint32_t names, values;   // that are left, and those of the name that was read last
} cairo_wire_head;
cairo_wire_head cairo_wire_head_of(const char *buf, size_t len);
// The next name, past the values that were not read. False at the end, and
// for bytes that are no such map.
bool cairo_wire_head_name(cairo_wire_head *h, const char **name, uint32_t *len);
// The next value of that name; false, and an empty one, when there is none.
bool cairo_wire_head_value(cairo_wire_head *h, const char **value, uint32_t *len);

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

#endif
