// Cairo\Native::call() for a quick native function: found by its name in a
// table that is made once, called in Go by its number with the arguments
// where this thread packed them, and answered into room on this stack.
// Every other name goes on to Cairo\Native in PHP (php/native.php).

#include <limits.h>

#include <php.h>
#include <zend_exceptions.h>
#include <zend_smart_str.h>

#include "extension.h"
#include "native_quick.h"
#include "native_rust.h"
#include "wire.h"
#include "own.h"

int goNativeName(int i, char *buf, int size);
int goNativeRust(int id);
char *goNativeQuick(int id, cairo_native_call *call);

// unsafe: an answer that does not fit the caller's room is C memory, which
// both return for their caller to free.
MAKES_LIBC(goNativeQuick);
MAKES_LIBC(cairo_rust_quick);

// The longest name a function has (funcs.MaxName).
#define MAX_NAME 64
// A buffer for arguments that grew past this is not kept.
#define KEEP (64 * 1024)

// A quick function's name to its number plus one. Made at module startup
// and only read afterwards, by every thread.
static HashTable quick;

// A quick function's number to its number among the functions of a
// library in Rust, which are called from here, or -1 for one of Go's.
// Made with the table above.
static LIBC_LIST(int) rust_of;

// The buffer this thread packed its last call's arguments into, kept for
// the next: memory of the PHP request. A call takes it out of here while
// it packs, because packing an object runs PHP code (JsonSerializable),
// which can call a native function again, or suspend its fiber for
// another that does: that call finds none and packs into its own.
REQUEST_TEXT(kept);

void cairo_native_take(smart_str *buf)
{
	text_move_at(buf, text_of(&kept));
	if (buf->s != NULL) {
		ZSTR_LEN(buf->s) = 0;
	}
}

void cairo_native_give(smart_str *buf)
{
	if (text_of(&kept)->s == NULL && buf->s != NULL && buf->a <= KEEP) {
		text_move_at(text_of(&kept), buf);
	} else {
		text_drop_at(buf);
	}
}

static zend_class_entry *class_named(const char *name, size_t len)
{
	OWN_STR(str);
	str_new(&str, zend_string_init, name, len, 0);
	return zend_lookup_class(str_of(&str));
}

// Throws the Cairo\NativeException of a failure: its kind, a zero byte and
// its message, len bytes.
void cairo_native_throw(const char *text, size_t len)
{
	const char *end = memchr(text, 0, len);
	size_t kind_len = end != NULL ? (size_t)(end - text) : len;
	zend_class_entry *ce = class_named(ZEND_STRL("Cairo\\NativeException"));
	if (ce == NULL || ce->constructor == NULL) {
		if (!EG(exception)) {
			zend_throw_error(NULL, "Cairo\\Native: no Cairo\\NativeException to throw");
		}
		return;
	}
	OWN_VAL(ex);
	if (object_init_ex(val_of(&ex), ce) == FAILURE) {
		return;
	}
	OWN_ARGS(told, 2);   // its kind and its message
	OWN_VAL(none);
	ZVAL_STRINGL(arg(told, 0), text, kind_len);
	if (end != NULL) {
		ZVAL_STRINGL(arg(told, 1), end + 1, len - kind_len - 1);
	} else {
		ZVAL_EMPTY_STRING(arg(told, 1));
	}
	if (own_call_known(ce->constructor, Z_OBJ_P(val_of(&ex)), told, &none)) {
		zval thrown;   // PHP takes the object with its count
		ZVAL_UNDEF(&thrown);
		val_move(&thrown, &ex);
		zend_throw_exception_object(&thrown);
	}
}

// The answer of a call as the PHP value it stands for, or its exception.
static void answer(const cairo_native_call *call, const char *res, zval *return_value)
{
	static const char malformed[] = "internal\0cairo: malformed answer from a native function";
	if (call->len < 0 || (res == call->room && call->len > call->size)) {
		cairo_native_throw(malformed, sizeof(malformed) - 1);
	} else if (call->failed) {
		cairo_native_throw(res, (size_t)call->len);
	} else if (call->len == 0) {
		RETVAL_NULL(); // a result of none
	} else if (cairo_wire_decode(res, (size_t)call->len, return_value) == FAILURE) {
		cairo_native_throw(malformed, sizeof(malformed) - 1);
	}
}

// Cairo\Native::later($name, $args), which is PHP: the call of a function
// that a fiber waits for, and the failure of a name that no function has.
// native is the class call() was called on, or NULL.
void cairo_native_later(zend_class_entry *native, zend_string *name, zval *args, zval *return_value)
{
	zend_function *later = native != NULL ? zend_hash_str_find_ptr(&native->function_table, ZEND_STRL("later")) : NULL;
	if (later == NULL) {
		native = class_named(ZEND_STRL("Cairo\\Native")); // called under the parent's own name, or as a function
		later = native != NULL ? zend_hash_str_find_ptr(&native->function_table, ZEND_STRL("later")) : NULL;
	}
	if (later == NULL || !(later->common.fn_flags & ZEND_ACC_STATIC)) {
		if (!EG(exception)) {
			zend_throw_error(NULL, "Cairo\\Native: no Cairo\\Native::later() to call");
		}
		return;
	}
	OWN_ARGS(params, 2);
	val_set_str_shared(arg(params, 0), name);
	val_share(arg(params, 1), args);
	// Under the class that call() was called on, as PHP calls a static method.
	zend_call_known_function(later, NULL, native, return_value, 2, arg(params, 0), NULL);
}

// Runs quick function id with the arguments packed in buf, which stays the
// caller's, and makes return_value of its answer, or throws.
void cairo_native_run(int id, smart_str *buf, zval *return_value)
{
	if (ZSTR_LEN(buf->s) > INT_MAX) {
		zend_value_error("Cairo\\Native: the arguments are larger than 2 GB");
		return;
	}
	char room[CAIRO_NATIVE_ROOM];
	cairo_native_call call = {ZSTR_VAL(buf->s), (int)ZSTR_LEN(buf->s), room, (int)sizeof(room), 0, 0, NULL};
	int rust = libc_list_at(&rust_of, id);
	bool fatal = false;
	{
		OWN_LIBC(char, far);
		if (rust >= 0) {
			libc_new(far, cairo_rust_quick, rust, &call);
		} else {
			libc_new(far, goNativeQuick, id, &call);
		}
		if (libc_of(far) == NULL) {
			answer(&call, room, return_value);
			return;
		}
		// A long answer is C memory, which a fatal error on the way (it does
		// not fit in memory_limit) would leave behind: the error goes on
		// once the answer's owner has let go of it.
		zend_try {
			answer(&call, libc_of(far), return_value);
		} zend_catch {
			fatal = true;
		} zend_end_try();
	}
	if (fatal) {
		zend_bailout();
	}
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_native_call, 0, 1, IS_MIXED, 0)
	ZEND_ARG_TYPE_INFO(0, name, IS_STRING, 0)
	ZEND_ARG_TYPE_INFO_WITH_DEFAULT_VALUE(0, args, IS_ARRAY, 0, "[]")
ZEND_END_ARG_INFO()

// Cairo\Internal\NativeCall::call(string $name, array $args = []): mixed
// Native::call(), which Cairo\Native inherits.
static ZEND_METHOD(Cairo_Internal_NativeCall, call)
{
	zend_string *name;
	zval *args = NULL, none;
	// Null is no name, also where types are not strict. An argument after
	// the two is refused, as by every internal function.
	if (ZEND_NUM_ARGS() > 0 && Z_TYPE_P(ZEND_CALL_ARG(execute_data, 1)) == IS_NULL) {
		zend_argument_type_error(1, "must be of type string, null given");
		RETURN_THROWS();
	}
	ZEND_PARSE_PARAMETERS_START(1, 2)
		Z_PARAM_STR(name)
		Z_PARAM_OPTIONAL
		Z_PARAM_ARRAY(args)
	ZEND_PARSE_PARAMETERS_END();
	if (args == NULL) {
		ZVAL_EMPTY_ARRAY(&none);
		args = &none;
	}
	uintptr_t id = (uintptr_t)zend_hash_find_ptr(&quick, name);
	if (id == 0) {
		// A function that a fiber waits for, or no function at all:
		// Cairo\Native, the class this was called on, has the rest in PHP.
		cairo_native_later(zend_get_called_scope(execute_data), name, args, return_value);
		return;
	}
	OWN_TEXT(buf);
	cairo_native_take(text_of(&buf));
	if (cairo_wire_encode(Z_ARRVAL_P(args), text_of(&buf)) == SUCCESS) {
		cairo_native_run((int)id - 1, text_of(&buf), return_value);
	}
	cairo_native_give(text_of(&buf));
}

static const zend_function_entry native_call_methods[] = {
	ZEND_ME(Cairo_Internal_NativeCall, call, arginfo_native_call, ZEND_ACC_PUBLIC | ZEND_ACC_STATIC)
	ZEND_FE_END
};

static void native_startup(void)
{
	// Cairo\Native gets call() by extending this class: written in PHP it
	// cost a PHP call around the lines above, 68 ns of a call of 300.
	zend_class_entry ce;
	INIT_CLASS_ENTRY(ce, "Cairo\\Internal\\NativeCall", native_call_methods);
	zend_register_internal_class(&ce)->ce_flags |= ZEND_ACC_EXPLICIT_ABSTRACT_CLASS;

	zend_hash_init(&quick, 0, NULL, NULL, 1);
	char name[MAX_NAME];
	for (int i = 0;; i++) {
		int len = goNativeName(i, name, (int)sizeof(name));
		if (len < 0) {
			break;
		}
		// A number's place is its index, so a list with one missing would
		// answer for another function: with no memory the server does not
		// start.
		if (!libc_list_push(&rust_of, goNativeRust(i))) {
			zend_error_noreturn(E_CORE_ERROR, "cairo: no memory for the list of native functions");
		}
		zend_hash_str_add_ptr(&quick, name, (size_t)len, (void *)(uintptr_t)(i + 1));
	}
}

// The kept buffer is the request's memory: freed with it, while it is
// still there. The layer forgets it once that memory is gone.
static void native_request_shutdown(void)
{
	text_drop(&kept);
}

const cairo_extension cairo_native_quick = {
	.startup = native_startup,
	.request_shutdown = native_request_shutdown,
};
