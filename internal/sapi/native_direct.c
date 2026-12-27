// A native function as a PHP function of its own: geo.distance is
// Native\Geo\distance(from: $a, to: $b). The functions are made at module
// startup, one for each function the binary registered and no other, and
// the parameters are the fields of the function's argument.

#include <php.h>
#include <zend_exceptions.h>
#include <zend_smart_str.h>

#include "extension.h"
#include "native_direct.h"
#include "native_quick.h"
#include "native_rust.h"
#include "wire.h"
#include "own.h"

int goNativeDirect(int i, char *buf, int size);
int goNativeRust(int id);
uint64_t goNativeScalars(int id, uint64_t *slots, int n, cairo_native_call *call);

// What PHP passes for a parameter. Keep in sync with internal/funcs/direct.go.
enum { KIND_MIXED = 0, KIND_BOOL, KIND_INT, KIND_FLOAT, KIND_STRING, KIND_ARRAY, KIND_MASK = 0x7f, KIND_NULL = 0x80 };

// How a function is called (goNativeDirect).
enum {
	CALL_SCALARS = 1, // numbers alone: eight bytes each, nothing packed
	CALL_ARRAY = 2,   // one parameter, the array that Cairo\Native::call() takes
};

#define MAX_PARAMS 32 // funcs.MaxParams
#define MAX_SLOTS 8   // funcs.MaxSlots
#define MAX_NAME 64   // funcs.MaxName, and the longest name of a parameter
#define MAX_PHP_NAME (2 * MAX_NAME) // "Native" and a name with a backslash for each dot

typedef struct direct_param {
	zend_string *name; // interned for the process: a key of the arguments
	uint8_t kind;      // KIND_*, with KIND_NULL where null is passed on
	bool optional;     // null stands for "not passed"
} direct_param;

// One function. Made at module startup and only read afterwards.
typedef struct direct_fn {
	zend_string *name; // as it was registered: what Cairo\Native::later() is asked for
	int quick;         // its number among the quick functions, or -1 for one that a fiber waits for
	int rust;          // a quick function of a library in Rust: its number there, or -1
	uint8_t call;      // CALL_*
	uint8_t result;    // KIND_* of the result, with KIND_NULL where it may be null
	uint8_t n, required;
	LIBC_MEM(direct_param) params; // n of them
} direct_fn;

// A PHP function to its direct_fn. PHP has six reserved pointers for a
// function, which every extension of the process shares, and the one that
// Cairo has is the non-blocking list's (nonblock.c), so the function is
// found by its address: one lookup with no hashing of a string. The
// low bits of an address are zero and would put every key in a few
// chains of the table, so they are shifted out.
static HashTable functions;
#define KEY_OF(fn) ((zend_ulong)((uintptr_t)(fn) >> 4))

// An argument as its parameter takes it.
typedef struct direct_arg {
	zval *value; // borrowed: the call's own argument, or scalar; NULL for one that was not passed, or null where that means the same
	zval scalar; // what a bool, an int or a float was read as
} direct_arg;

static const char *kind_name(uint8_t kind)
{
	switch (kind & KIND_MASK) {
	case KIND_BOOL:
		return "bool";
	case KIND_INT:
		return "int";
	case KIND_FLOAT:
		return "float";
	case KIND_STRING:
		return "string";
	case KIND_ARRAY:
		return "object|array";
	}
	return "mixed";
}

// Reads argument i as its parameter's type, by PHP's own rules for a
// function's arguments (strict_types of the caller's file included).
// FAILURE with a TypeError thrown.
static int read_arg(const direct_param *p, uint32_t i, zval *z, direct_arg *arg)
{
	arg->value = NULL;
	if (Z_TYPE_P(z) == IS_NULL && (p->optional || (p->kind & KIND_NULL))) {
		return SUCCESS;
	}
	bool ok = true, is_null = false;
	switch (p->kind & KIND_MASK) {
	case KIND_BOOL: {
		bool b = false;   // what PHP refused leaves it unset
		ok = zend_parse_arg_bool(z, &b, &is_null, false, i + 1);
		ZVAL_BOOL(&arg->scalar, b);
		break;
	}
	case KIND_INT: {
		zend_long l = 0;
		ok = zend_parse_arg_long(z, &l, &is_null, false, i + 1);
		ZVAL_LONG(&arg->scalar, l);
		break;
	}
	case KIND_FLOAT: {
		double d = 0;
		ok = zend_parse_arg_double(z, &d, &is_null, false, i + 1);
		ZVAL_DOUBLE(&arg->scalar, d);
		break;
	}
	case KIND_STRING: {
		// What PHP reads as a string it makes one in the argument's own place.
		zend_string *s;
		if (zend_parse_arg_str(z, &s, false, i + 1)) {
			arg->value = z;
			return SUCCESS;
		}
		ok = false;
		break;
	}
	case KIND_ARRAY:
		if (Z_TYPE_P(z) == IS_ARRAY || Z_TYPE_P(z) == IS_OBJECT) {
			arg->value = z;
			return SUCCESS;
		}
		ok = false;
		break;
	default:
		arg->value = z;
		return SUCCESS;
	}
	if (!ok) {
		if (!EG(exception)) {
			zend_argument_type_error(i + 1, "must be of type %s%s, %s given",
				(p->optional || (p->kind & KIND_NULL)) ? "?" : "", kind_name(p->kind), zend_zval_value_name(z));
		}
		return FAILURE;
	}
	arg->value = &arg->scalar; // one store for every number and bool: a choice of two pointers here cost each of them two instructions
	return SUCCESS;
}

// The failure of a call with numbers alone that did not fit the call's
// room, which the call has no more.
static char *far_of(cairo_native_call *call)
{
	char *far = call->far;
	call->far = NULL;
	return far;
}
// unsafe: goNativeScalars and cairo_rust_scalars leave such a failure in C
// memory for their caller to free (far of a cairo_native_call).
MAKES_LIBC(far_of);

// Throws the failure of a call with numbers alone, which is in the call's
// room or, when it is longer, in C memory that is freed here.
static void throw_failure(cairo_native_call *call)
{
	bool fatal = false;
	{
		OWN_LIBC(char, far);
		libc_new(far, far_of, call);
		if (libc_of(far) == NULL) {
			cairo_native_throw(call->room, call->len < 0 || call->len > call->size ? 0 : (size_t)call->len);
			return;
		}
		// A fatal error on the way (the message does not fit in
		// memory_limit) would leave the C memory behind: the error goes on
		// once the failure's owner has let go of it.
		zend_try {
			cairo_native_throw(libc_of(far), call->len < 0 ? 0 : (size_t)call->len);
		} zend_catch {
			fatal = true;
		} zend_end_try();
	}
	if (fatal) {
		zend_bailout();
	}
}

// The call with numbers alone: each argument as eight bytes, and the
// result the same way.
static void call_scalars(const direct_fn *f, const direct_arg *args, uint32_t argc, zval *return_value)
{
	uint64_t slots[MAX_SLOTS] = {0};
	for (uint32_t i = 0; i < argc; i++) {
		const zval *v = args[i].value;
		if (v == NULL) {
			continue; // not passed: the zero value
		}
		if (Z_TYPE_P(v) == IS_DOUBLE) {
			memcpy(&slots[i], &Z_DVAL_P(v), sizeof(uint64_t));
		} else if (Z_TYPE_P(v) == IS_LONG) {
			slots[i] = (uint64_t)Z_LVAL_P(v);
		} else {
			slots[i] = Z_TYPE_P(v) == IS_TRUE;
		}
	}
	char room[512]; // for a failure: its kind, a zero byte and its message
	cairo_native_call call = {NULL, 0, room, (int)sizeof(room), 0, 0, NULL};
	uint64_t bits = f->rust >= 0 ? cairo_rust_scalars(f->rust, slots, f->n, &call) : goNativeScalars(f->quick, slots, f->n, &call);
	if (call.failed) {
		throw_failure(&call);
		return;
	}
	switch (f->result & KIND_MASK) {
	case KIND_BOOL:
		RETURN_BOOL(bits != 0);
	case KIND_FLOAT: {
		double d;
		memcpy(&d, &bits, sizeof(d));
		RETURN_DOUBLE(d);
	}
	default:
		RETURN_LONG((zend_long)bits);
	}
}

// Packs the arguments as the map that the function reads, each under its
// parameter's name, with no PHP array in between.
static int pack(const direct_fn *f, direct_arg *args, uint32_t argc, smart_str *out)
{
	uint32_t count = 0;
	for (uint32_t i = 0; i < argc; i++) {
		count += args[i].value != NULL;
	}
	char tag = TAG_MAP;
	smart_str_appendl(out, &tag, 1);
	smart_str_appendl(out, (const char *)&count, sizeof(count));
	for (uint32_t i = 0; i < argc; i++) {
		if (args[i].value == NULL) {
			continue;
		}
		const zend_string *name = libc_mem_at(f->params, i).name;
		uint32_t len = (uint32_t)ZSTR_LEN(name);
		smart_str_appendl(out, (const char *)&len, sizeof(len));
		smart_str_appendl(out, ZSTR_VAL(name), len);
		if (cairo_wire_encode_member(args[i].value, out) == FAILURE) {
			return FAILURE;
		}
	}
	return SUCCESS;
}

// The arguments as the array that Cairo\Native::later() takes.
static void as_array(const direct_fn *f, direct_arg *args, uint32_t argc, zval *out)
{
	array_init_size(out, argc);
	for (uint32_t i = 0; i < argc; i++) {
		if (args[i].value != NULL) {
			arr_put_shared_under(out, libc_mem_at(f->params, i).name, args[i].value);
		}
	}
}

// Holds a result to the type that PHP was told the function returns.
// PHP does not check what an internal function returns, and opcache and
// its JIT compile the code around a call by the declared type: a value
// of another type there is read as what it is not. So a function whose
// result is not what its registration said fails its call, whatever
// language it is written in.
static void hold_result(const direct_fn *f, zval *return_value)
{
	if (EG(exception)) {
		return;
	}
	bool fits;
	switch (f->result & KIND_MASK) {
	case KIND_BOOL:
		fits = Z_TYPE_P(return_value) == IS_TRUE || Z_TYPE_P(return_value) == IS_FALSE;
		break;
	case KIND_INT:
		fits = Z_TYPE_P(return_value) == IS_LONG;
		break;
	case KIND_FLOAT:
		fits = Z_TYPE_P(return_value) == IS_DOUBLE;
		break;
	case KIND_STRING:
		fits = Z_TYPE_P(return_value) == IS_STRING;
		break;
	case KIND_ARRAY:
		fits = Z_TYPE_P(return_value) == IS_ARRAY;
		break;
	default:
		return; // mixed
	}
	if (fits || (Z_TYPE_P(return_value) == IS_NULL && (f->result & KIND_NULL))) {
		return;
	}
	static const char wrong[] = "internal\0cairo: the result is not of the type the function was registered with";
	val_drop(return_value);
	ZVAL_NULL(return_value);
	cairo_native_throw(wrong, sizeof(wrong) - 1);
}

// The direct_fn of the PHP function that runs. A closure of one
// (distance(...), Closure::fromCallable()) runs a copy of the function
// that the closure has, at another address: the copy's name says whose.
static const direct_fn *running(const zend_function *fn)
{
	const direct_fn *f = zend_hash_index_find_ptr(&functions, KEY_OF(fn));
	if (EXPECTED(f != NULL) || fn->common.function_name == NULL) {
		return f;
	}
	OWN_STR(key);
	str_new(&key, zend_string_tolower, fn->common.function_name);
	const zend_function *own = zend_hash_find_ptr(EG(function_table), str_of(&key));
	return own != NULL ? zend_hash_index_find_ptr(&functions, KEY_OF(own)) : NULL;
}

// Every function made here runs this.
static ZEND_NAMED_FUNCTION(native_direct)
{
	const direct_fn *f = running(execute_data->func);
	uint32_t argc = ZEND_NUM_ARGS();
	if (f == NULL) {
		zend_throw_error(NULL, "Cairo\\Native: this is no native function");
		RETURN_THROWS();
	}
	if (argc < f->required || argc > f->n) {
		zend_wrong_parameters_count_error(f->required, f->n);
		RETURN_THROWS();
	}
	if (f->call & CALL_ARRAY) {
		zval none, *array = argc > 0 ? ZEND_CALL_ARG(execute_data, 1) : NULL;
		if (array == NULL) {
			ZVAL_EMPTY_ARRAY(&none);
			array = &none;
		} else if (Z_TYPE_P(array) != IS_ARRAY) {
			zend_argument_type_error(1, "must be of type array, %s given", zend_zval_value_name(array));
			RETURN_THROWS();
		}
		if (f->quick < 0) {
			cairo_native_later(NULL, f->name, array, return_value);
			hold_result(f, return_value);
			return;
		}
		smart_str buf = {0};
		cairo_native_take(&buf);
		if (cairo_wire_encode(Z_ARRVAL_P(array), &buf) == SUCCESS) {
			cairo_native_run(f->quick, &buf, return_value);
			hold_result(f, return_value);
		}
		cairo_native_give(&buf);
		return;
	}
	direct_arg args[MAX_PARAMS];
	const direct_param *params = libc_mem_first(f->params, argc);
	for (uint32_t i = 0; i < argc; i++) {
		if (read_arg(&params[i], i, ZEND_CALL_ARG(execute_data, i + 1), &args[i]) == FAILURE) {
			RETURN_THROWS();
		}
	}
	if (f->quick < 0) {
		OWN_VAL(array);
		as_array(f, args, argc, val_of(&array));
		cairo_native_later(NULL, f->name, val_of(&array), return_value);
		hold_result(f, return_value);
		return;
	}
	if (f->call & CALL_SCALARS) {
		call_scalars(f, args, argc, return_value); // the result is made of its declared kind
		return;
	}
	smart_str buf = {0};
	cairo_native_take(&buf);
	if (pack(f, args, argc, &buf) == SUCCESS) {
		cairo_native_run(f->quick, &buf, return_value);
		hold_result(f, return_value);
	}
	cairo_native_give(&buf);
}

// The type of a parameter of a kind, or of a result, which is never an object.
static zend_type type_of(uint8_t kind, bool null, bool result)
{
	uint32_t mask;
	switch (kind & KIND_MASK) {
	case KIND_BOOL:
		mask = MAY_BE_BOOL;
		break;
	case KIND_INT:
		mask = MAY_BE_LONG;
		break;
	case KIND_FLOAT:
		mask = MAY_BE_DOUBLE;
		break;
	case KIND_STRING:
		mask = MAY_BE_STRING;
		break;
	case KIND_ARRAY:
		mask = result ? MAY_BE_ARRAY : MAY_BE_ARRAY | MAY_BE_OBJECT;
		break;
	default:
		return (zend_type)ZEND_TYPE_INIT_MASK(MAY_BE_ANY);
	}
	if (null || (kind & KIND_NULL)) {
		mask |= MAY_BE_NULL;
	}
	return (zend_type)ZEND_TYPE_INIT_MASK(mask);
}

// A description as goNativeDirect writes it, read with every length
// checked: what Go wrote is trusted, a mistake in it is not survived.
typedef struct reader {
	const unsigned char *at, *end;
	bool cut;
} reader;

static unsigned byte(reader *r)
{
	if (r->at >= r->end) {
		r->cut = true;
		return 0;
	}
	return *r->at++;
}

// A string of at most max bytes behind its length, where it is: good while
// the description is.
static const char *text(reader *r, size_t *len, size_t max)
{
	*len = byte(r);
	if (*len > max || (size_t)(r->end - r->at) < *len) {
		r->cut = true;
		*len = 0;
	}
	const char *s = (const char *)r->at;
	r->at += *len;
	return s;
}

static ZEND_COLD ZEND_NORETURN void unreadable(void)
{
	zend_error_noreturn(E_CORE_ERROR, "cairo: a native function with a description that cannot be read");
}

static ZEND_COLD ZEND_NORETURN void no_memory(void)
{
	zend_error_noreturn(E_CORE_ERROR, "cairo: no memory for a native function");
}

// Makes the PHP function of one description. Its memory is the process's
// and stays: PHP reads the argument info of a function, and the names in
// it, for as long as the function is there.
static void make(reader *r)
{
	unsigned call = byte(r), result = byte(r), n = byte(r), required = byte(r);
	// Four bytes, the lowest first, of a number that may be negative: put
	// together unsigned, as a shift of a negative int is undefined.
	uint32_t bits = byte(r);
	bits |= (uint32_t)byte(r) << 8;
	bits |= (uint32_t)byte(r) << 16;
	bits |= (uint32_t)byte(r) << 24;
	int quick = (int32_t)bits;
	size_t php_len, name_len;
	const char *php_at = text(r, &php_len, MAX_PHP_NAME);
	const char *name = text(r, &name_len, MAX_NAME);
	if (r->cut || n > MAX_PARAMS || required > n || ((call & CALL_SCALARS) && n > MAX_SLOTS)) {
		unreadable();
	}
	char php[MAX_PHP_NAME + 1] = {0}; // PHP reads a function's name up to a zero byte, and keeps its own
	memcpy(php, php_at, php_len);
	OWN_LIBC_MEM(direct_fn, made);
	OWN_LIBC_MEM(zend_internal_arg_info, info);
	if (!libc_mem_new(made, 1) || !libc_mem_new(info, n + 1) || !libc_mem_new(libc_mem_at(made, 0).params, n)) {
		no_memory();
	}
	direct_fn *f = &libc_mem_at(made, 0);
	f->name = zend_string_init_interned(name, name_len, 1);
	f->quick = quick;
	f->rust = quick >= 0 ? goNativeRust(quick) : -1;
	f->call = (uint8_t)call;
	f->result = (uint8_t)result;
	f->n = (uint8_t)n;
	f->required = (uint8_t)required;

	libc_mem_at(info, 0).name = (const char *)(uintptr_t)required;
	libc_mem_at(info, 0).type = type_of((uint8_t)result, false, true);
	for (unsigned i = 0; i < n; i++) {
		unsigned kind = byte(r);
		size_t len;
		const char *param = text(r, &len, MAX_NAME);
		if (r->cut) {
			unreadable();
		}
		direct_param *p = &libc_mem_at(f->params, i);
		p->name = zend_string_init_interned(param, len, 1);
		p->kind = (uint8_t)kind;
		p->optional = i >= required;
		zend_internal_arg_info *of = &libc_mem_at(info, i + 1);
		of->name = ZSTR_VAL(p->name); // the process's, as the string is
		if (call & CALL_ARRAY) {
			of->type = (zend_type)ZEND_TYPE_INIT_MASK(MAY_BE_ARRAY);
			of->default_value = "[]";
		} else {
			of->type = type_of((uint8_t)kind, i >= required, false);
			of->default_value = i >= required ? "null" : NULL;
		}
	}
	zend_function_entry entries[2] = {{php, native_direct, libc_mem_give(info), n, 0}, {0}};
	zend_function *fn = NULL;
	if (zend_register_functions(NULL, entries, NULL, MODULE_PERSISTENT) == SUCCESS) {
		fn = zend_hash_str_find_ptr_lc(CG(function_table), php, php_len);
	}
	if (fn == NULL || fn->type != ZEND_INTERNAL_FUNCTION || fn->internal_function.handler != native_direct) {
		zend_error_noreturn(E_CORE_ERROR, "cairo: the native function %s() could not be made", php);
	}
	zend_hash_index_add_new_ptr(&functions, KEY_OF(fn), libc_mem_give(made));
}

static void direct_startup(void)
{
	zend_hash_init(&functions, 16, NULL, NULL, 1);
	// Room for the longest description: the names and MAX_PARAMS parameters.
	char buf[16 + MAX_PHP_NAME + MAX_NAME + MAX_PARAMS * (MAX_NAME + 2)];
	for (int i = 0;; i++) {
		int len = goNativeDirect(i, buf, (int)sizeof(buf));
		if (len < 0) {
			break;
		}
		reader r = {(const unsigned char *)buf, (const unsigned char *)buf + len, false};
		make(&r);
	}
}

const cairo_extension cairo_native_direct = {
	.startup = direct_startup,
};
