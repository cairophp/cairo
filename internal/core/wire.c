// internal/wire's values in C: Go's events decoded into PHP values, and the
// arguments of a Go operation encoded from them. The decoder checks every
// length against what is left of the buffer before it is used, and nesting
// is limited both ways, so a malformed buffer fails instead of reading past
// its end and an array that holds itself fails instead of never ending.

#include <string.h>

#include <php.h>
#include <ext/json/php_json.h>
#include <zend_smart_str.h>

#include "record.h"
#include "wire.h"
#include "request_memory.h"
#include "own.h"

#define WIRE_MAX_DEPTH 64

// The decoder takes this many levels more than an encoder makes. A value
// that is as deep as an encoder allows (a gRPC message) reaches PHP inside
// an event: under a key, in an operation's result, in a list of messages.
// That event must still decode.
#define WIRE_WRAP_DEPTH 8

// PHP's JSON error is the app's: json_last_error() tells of the app's own
// last call. PHP's encoder writes it at every call and its decoder when it
// fails, so what Cairo encodes and decodes for itself puts it back.
#if PHP_VERSION_ID >= 80600
typedef php_json_error_details json_error;
#define APPS_JSON_ERROR JSON_G(error_details)
#else
typedef php_json_error_code json_error;
#define APPS_JSON_ERROR JSON_G(error_code)
#endif

typedef struct {
	const unsigned char *p;
	const unsigned char *end;
	// The bytes of the string that ends the value, when they are not behind
	// its length: only that string gets them, and once.
	const char *tail;
	size_t tn;
} wire_reader;

// The keys of the events that Go sends (wire.AppendKey in Go), as strings
// that PHP keeps for the life of the process: a request has a dozen of them,
// and each was a string to make, to hash and to free. A key that is not here,
// or that another one's place hides, is made as any other. Written once, at
// startup, and read by every thread.
static const char *const event_keys[] = {
	"type", "id", "error", "deadline", "values", "tls", "result", "port", "name", "method", "message",
	"tmp_name", "stream", "size", "service", "server_streaming", "script", "route", "root", "remote",
	"raw_path", "query", "proto", "path_info", "path", "params", "io", "host", "head", "handler",
	"full_path", "form", "files", "file", "field", "client_streaming", "body", "args",
};
#define KEY_PLACES 128
static zend_string *known_keys[KEY_PLACES];

static zend_always_inline uint32_t key_place(const char *key, uint32_t len)
{
	return (len + (unsigned char)key[0] * 36 + (unsigned char)key[len - 1] * 3) & (KEY_PLACES - 1);
}

void cairo_wire_startup(void)
{
	for (size_t i = 0; i < sizeof(event_keys) / sizeof(event_keys[0]); i++) {
		uint32_t len = (uint32_t)strlen(event_keys[i]), at = key_place(event_keys[i], len);
		if (known_keys[at] == NULL) {
			known_keys[at] = zend_string_init_interned(event_keys[i], len, true);
		}
	}
}

static zend_always_inline zend_string *known_key(const char *key, uint32_t len)
{
	if (len == 0) {
		return NULL;
	}
	zend_string *known = known_keys[key_place(key, len)];
	return known != NULL && ZSTR_LEN(known) == len && memcmp(ZSTR_VAL(known), key, len) == 0 ? known : NULL;
}

static zend_always_inline int read_u32(wire_reader *r, uint32_t *out)
{
	if (r->end - r->p < 4) {
		return FAILURE;
	}
	*out = (uint32_t)r->p[0] | (uint32_t)r->p[1] << 8 | (uint32_t)r->p[2] << 16 | (uint32_t)r->p[3] << 24;
	r->p += 4;
	return SUCCESS;
}

static int read_u64(wire_reader *r, uint64_t *out)
{
	if (r->end - r->p < 8) {
		return FAILURE;
	}
	uint64_t v = 0;
	for (int i = 7; i >= 0; i--) {
		v = v << 8 | r->p[i];
	}
	*out = v;
	r->p += 8;
	return SUCCESS;
}

// A length-prefixed run of bytes, checked to fit in the buffer.
static zend_always_inline int read_bytes(wire_reader *r, const char **s, uint32_t *len)
{
	if (read_u32(r, len) == FAILURE) {
		return FAILURE;
	}
	if (r->tail != NULL && r->p == r->end && *len == r->tn) {
		*s = r->tail;
		r->tail = NULL;
		return SUCCESS;
	}
	if ((uint64_t)(r->end - r->p) < *len) {
		return FAILURE;
	}
	*s = (const char *)r->p;
	r->p += *len;
	return SUCCESS;
}

// Frees what was decoded into out so far. out is null from then on: its
// owner may free it once more, as PHP does with the result of a function
// that throws.
static int drop(zval *out)
{
	val_drop(out);
	ZVAL_NULL(out);
	return FAILURE;
}

static int decode_value(wire_reader *r, zval *out, int depth);

// Decodes the struct of a Go function's result (record.h): the number of its
// names and its values.
static int decode_record(wire_reader *r, zval *out, int depth)
{
	if (depth >= WIRE_MAX_DEPTH + WIRE_WRAP_DEPTH || r->end - r->p < 2) {
		return FAILURE;
	}
	uint32_t number = (uint32_t)r->p[0] | (uint32_t)r->p[1] << 8;
	r->p += 2;
	if (cairo_record_new(number, out) == FAILURE) {
		return FAILURE;
	}
	// The array has every name already, so nothing moves its elements while
	// their values are read, and one whose value fails is null.
	uint32_t n = zend_hash_num_elements(Z_ARRVAL_P(out));
	for (uint32_t i = 0; i < n; i++) {
		if (decode_value(r, &Z_ARRVAL_P(out)->arData[i].val, depth + 1) == FAILURE) {
			return drop(out);
		}
	}
	return SUCCESS;
}

static int decode_value(wire_reader *r, zval *out, int depth)
{
	if (r->p >= r->end) {
		return FAILURE;
	}
	unsigned char tag = *r->p++;
	uint64_t u;
	uint32_t n;
	const char *s;
	switch (tag) {
	case TAG_NULL:
		ZVAL_NULL(out);
		return SUCCESS;
	case TAG_FALSE:
		ZVAL_FALSE(out);
		return SUCCESS;
	case TAG_TRUE:
		ZVAL_TRUE(out);
		return SUCCESS;
	case TAG_INT:
		if (read_u64(r, &u) == FAILURE) {
			return FAILURE;
		}
		ZVAL_LONG(out, (zend_long)(int64_t)u);
		return SUCCESS;
	case TAG_FLOAT: {
		if (read_u64(r, &u) == FAILURE) {
			return FAILURE;
		}
		double d;
		memcpy(&d, &u, sizeof(d));
		ZVAL_DOUBLE(out, d);
		return SUCCESS;
	}
	case TAG_STRING:
		if (read_bytes(r, &s, &n) == FAILURE) {
			return FAILURE;
		}
		ZVAL_STRINGL_FAST(out, s, n);
		return SUCCESS;
	case TAG_JSON: {
		if (read_bytes(r, &s, &n) == FAILURE) {
			return FAILURE;
		}
		// PHP's JSON scanner stops at a NUL byte past the end, so it gets
		// its own terminated copy rather than the middle of the buffer.
		OWN_STR(json);
		str_new(&json, zend_string_init, s, n, 0);
		json_error apps = APPS_JSON_ERROR;
		int rc = php_json_decode_ex(out, ZSTR_VAL(str_of(&json)), n, PHP_JSON_OBJECT_AS_ARRAY, PHP_JSON_PARSER_DEFAULT_DEPTH);
		APPS_JSON_ERROR = apps;
		return rc;
	}
	case TAG_LIST:
	case TAG_MAP:
		if (depth >= WIRE_MAX_DEPTH + WIRE_WRAP_DEPTH || read_u32(r, &n) == FAILURE) {
			return FAILURE;
		}
		// Each entry takes at least one byte (two for a list item's tag, five
		// for a key and tag), so a count beyond what is left is malformed.
		if ((uint64_t)n > (uint64_t)(r->end - r->p)) {
			return FAILURE;
		}
		array_init_size(out, n);
		for (uint32_t i = 0; i < n; i++) {
			zval v;
			if (tag == TAG_LIST) {
				if (decode_value(r, &v, depth + 1) == FAILURE) {
					return drop(out);
				}
				zend_hash_next_index_insert_new(Z_ARRVAL_P(out), &v);
				continue;
			}
			const char *key;
			uint32_t klen;
			if (read_bytes(r, &key, &klen) == FAILURE || decode_value(r, &v, depth + 1) == FAILURE) {
				return drop(out);
			}
			zend_string *known = known_key(key, klen);
			if (known != NULL) {
				zend_hash_update(Z_ARRVAL_P(out), known, &v);
				continue;
			}
			// symtable: numeric keys become integer keys, as json_decode does.
			zend_symtable_str_update(Z_ARRVAL_P(out), key, klen, &v);
		}
		return SUCCESS;
	case TAG_RECORD:
		return decode_record(r, out, depth);
	}
	return FAILURE;
}

// Decodes the one value that fills r.
static int decode_all(wire_reader r, zval *out)
{
	ZVAL_NULL(out);
	if (decode_value(&r, out, 0) == FAILURE) {
		return FAILURE;
	}
	return r.p == r.end && r.tail == NULL ? SUCCESS : drop(out);
}

int cairo_wire_decode(const char *buf, size_t len, zval *out)
{
	return decode_all((wire_reader){(const unsigned char *)buf, (const unsigned char *)buf + len, NULL, 0}, out);
}

int cairo_wire_decode_held(const char *buf, size_t len, zval *out)
{
	int ok = CAIRO_WIRE_FATAL;
	zend_try {
		ok = cairo_wire_decode(buf, len, out);
	} zend_end_try();
	return ok;
}

// Puts memory_limit back in force after an event was decoded, which the
// thread had `before` bytes without. False when that is more than the limit
// allows: for the thread, or for one request where each has it for itself.
static bool within_limit(size_t before)
{
	if (cairo_request_memory_on()) {
		return cairo_request_memory_took_event(before);
	}
	if (zend_set_memory_limit((size_t)PG(memory_limit)) == SUCCESS) {
		return true;
	}
	zend_mm_gc(zend_mm_get_heap());   // as the allocator does before it gives up
	return zend_set_memory_limit((size_t)PG(memory_limit)) == SUCCESS;
}

int cairo_wire_decode_event(const char *buf, size_t len, const char *tail, size_t tn, zval *out)
{
	size_t before = zend_memory_usage(false);
	zend_set_memory_limit((size_t)-1);
	int ok = decode_all((wire_reader){(const unsigned char *)buf, (const unsigned char *)buf + len, tail, tn}, out);
	if (within_limit(before)) {
		return ok;
	}
	drop(out);
	within_limit(zend_memory_usage(false));
	return CAIRO_WIRE_NO_ROOM;
}

static wire_reader head_reader(const cairo_wire_head *h)
{
	return (wire_reader){(const unsigned char *)h->p, (const unsigned char *)h->end, NULL, 0};
}

// Reads the tag of a list or a map and its count, 0 for anything else.
static uint32_t read_count(wire_reader *r, unsigned char tag)
{
	uint32_t n;
	return r->p < r->end && *r->p++ == tag && read_u32(r, &n) == SUCCESS ? n : 0;
}

cairo_wire_head cairo_wire_head_of(const char *buf, size_t len)
{
	wire_reader r = {(const unsigned char *)buf, (const unsigned char *)buf + len, NULL, 0};
	uint32_t names = read_count(&r, TAG_MAP);
	return (cairo_wire_head){(const char *)r.p, (const char *)r.end, names, 0};
}

bool cairo_wire_head_value(cairo_wire_head *h, const char **value, uint32_t *len)
{
	wire_reader r = head_reader(h);
	if (h->values == 0 || r.p >= r.end || *r.p++ != TAG_STRING || read_bytes(&r, value, len) == FAILURE) {
		h->values = 0;
		*value = "";
		*len = 0;
		return false;
	}
	h->values--;
	h->p = (const char *)r.p;
	return true;
}

bool cairo_wire_head_name(cairo_wire_head *h, const char **name, uint32_t *len)
{
	const char *value;
	uint32_t n;
	while (cairo_wire_head_value(h, &value, &n)) {
	}
	wire_reader r = head_reader(h);
	if (h->names == 0 || read_bytes(&r, name, len) == FAILURE) {
		h->names = 0;
		return false;
	}
	h->names--;
	h->values = read_count(&r, TAG_LIST);
	h->p = (const char *)r.p;
	return true;
}

int cairo_wire_find_int(const char *buf, size_t len, const char *key, int64_t *out)
{
	wire_reader r = {(const unsigned char *)buf, (const unsigned char *)buf + len, NULL, 0};
	size_t want = strlen(key);
	uint32_t n, klen, slen;
	uint64_t u;
	const char *k, *s;
	if (r.p >= r.end || *r.p++ != TAG_MAP || read_u32(&r, &n) == FAILURE) {
		return FAILURE;
	}
	while (n-- > 0 && read_bytes(&r, &k, &klen) == SUCCESS && r.p < r.end) {
		switch (*r.p++) {
		case TAG_NULL:
		case TAG_FALSE:
		case TAG_TRUE:
			continue;
		case TAG_INT:
			if (read_u64(&r, &u) == FAILURE) {
				return FAILURE;
			}
			if (klen == want && memcmp(k, key, want) == 0) {
				*out = (int64_t)u;
				return SUCCESS;
			}
			continue;
		case TAG_FLOAT:
			if (read_u64(&r, &u) == FAILURE) {
				return FAILURE;
			}
			continue;
		case TAG_STRING:
			if (read_bytes(&r, &s, &slen) == FAILURE) {
				return FAILURE;
			}
			continue;
		default:
			return FAILURE;   // a list or a map: the search does not go past one
		}
	}
	return FAILURE;
}

static void put_u32(smart_str *out, uint32_t v)
{
	char b[4] = {(char)(v & 0xff), (char)(v >> 8 & 0xff), (char)(v >> 16 & 0xff), (char)(v >> 24 & 0xff)};
	smart_str_appendl(out, b, 4);
}

static void put_u64(smart_str *out, uint64_t v)
{
	put_u32(out, (uint32_t)v);
	put_u32(out, (uint32_t)(v >> 32));
}

static int put_bytes(smart_str *out, const char *s, size_t len)
{
	if (len > UINT32_MAX) {
		return FAILURE;
	}
	put_u32(out, (uint32_t)len);
	smart_str_appendl(out, s, len);
	return SUCCESS;
}

static int encode_value(smart_str *out, zval *v, int depth);

// An array or the properties of a plain object: a list when the keys are
// 0, 1, 2, ... of an array, a map otherwise, with integer keys as text. The
// table is held while it is walked: PHP code that runs meanwhile (a
// JsonSerializable inside) and writes the array through a reference, or adds
// a property, writes a copy of its own, and the walk goes on over this one.
static int encode_table(smart_str *out, HashTable *ht, bool list, int depth)
{
	if (depth >= WIRE_MAX_DEPTH) {
		return FAILURE;
	}
	smart_str_appendc(out, list ? TAG_LIST : TAG_MAP);
	// The count is written once the entries are: a property table can hold
	// slots with no value, which are not entries.
	size_t count_at = ZSTR_LEN(out->s);
	put_u32(out, 0);
	uint32_t n = 0;
	zend_ulong index;
	zend_string *key;
	zval *v;
	EACH_KEY_VAL_IND(ht, index, key, v) {
		int ok = SUCCESS;
		if (key != NULL) {
			ok = put_bytes(out, ZSTR_VAL(key), ZSTR_LEN(key));
		} else if (!list) {
			char num[MAX_LENGTH_OF_LONG + 1];
			ok = put_bytes(out, num, (size_t)snprintf(num, sizeof(num), ZEND_LONG_FMT, (zend_long)index));
		}
		if (ok == FAILURE || encode_value(out, v, depth + 1) == FAILURE) {
			return FAILURE;
		}
		n++;
	}
	const char count[4] = {(char)(n & 0xff), (char)(n >> 8 & 0xff), (char)(n >> 16 & 0xff), (char)(n >> 24 & 0xff)};
	text_overwrite_at(out, count_at, count, sizeof(count));
	return SUCCESS;
}

// An object that is not a plain stdClass says itself how it is encoded
// (JsonSerializable, an enum's value, its public properties): PHP's json
// extension knows the rules, and Go reads its text.
static int encode_object(smart_str *out, zval *v)
{
	OWN_TEXT(json);
	json_error apps = APPS_JSON_ERROR;
	int ok = php_json_encode(text_of(&json), v, PHP_JSON_UNESCAPED_SLASHES | PHP_JSON_UNESCAPED_UNICODE);
	APPS_JSON_ERROR = apps;
	if (ok != SUCCESS || EG(exception) || text_of(&json)->s == NULL) {
		return FAILURE;
	}
	smart_str_appendc(out, TAG_JSON);
	return put_bytes(out, text_span(&json));
}

static int encode_value(smart_str *out, zval *v, int depth)
{
	ZVAL_DEREF(v);
	switch (Z_TYPE_P(v)) {
	case IS_NULL:
		smart_str_appendc(out, TAG_NULL);
		return SUCCESS;
	case IS_FALSE:
		smart_str_appendc(out, TAG_FALSE);
		return SUCCESS;
	case IS_TRUE:
		smart_str_appendc(out, TAG_TRUE);
		return SUCCESS;
	case IS_LONG:
		smart_str_appendc(out, TAG_INT);
		put_u64(out, (uint64_t)Z_LVAL_P(v));
		return SUCCESS;
	case IS_DOUBLE: {
		uint64_t bits;
		memcpy(&bits, &Z_DVAL_P(v), sizeof(bits));
		smart_str_appendc(out, TAG_FLOAT);
		put_u64(out, bits);
		return SUCCESS;
	}
	case IS_STRING:
		smart_str_appendc(out, TAG_STRING);
		return put_bytes(out, Z_STRVAL_P(v), Z_STRLEN_P(v));
	case IS_ARRAY:
		return encode_table(out, Z_ARRVAL_P(v), zend_array_is_list(Z_ARRVAL_P(v)), depth);
	case IS_OBJECT:
		if (Z_OBJCE_P(v) == zend_standard_class_def) {
			// As json_encode() takes them.
			HashTable *props = zend_get_properties_for(v, ZEND_PROP_PURPOSE_JSON);
			int ok = encode_table(out, props, false, depth);
			zend_release_properties(props);
			return ok;
		}
		return encode_object(out, v);
	}
	return FAILURE; // a resource
}

static int encoded(int status)
{
	if (status == FAILURE && !EG(exception)) {
		zend_value_error("what crosses to Go must be null, bool, int, float, string, array or object, nested at most %d deep", WIRE_MAX_DEPTH);
	}
	return status;
}

int cairo_wire_encode(HashTable *args, smart_str *out)
{
	return encoded(encode_table(out, args, zend_array_is_list(args), 0));
}

int cairo_wire_encode_value(zval *value, smart_str *out)
{
	return encoded(encode_value(out, value, 0));
}

int cairo_wire_encode_member(zval *value, smart_str *out)
{
	return encoded(encode_value(out, value, 1));
}
