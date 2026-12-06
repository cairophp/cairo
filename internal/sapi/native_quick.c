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
#include "wire.h"

int goNativeName(int i, char *buf, int size);
char *goNativeQuick(int id, cairo_native_call *call);

// Most results are a few bytes: one that fits here costs no memory of its own.
#define ROOM 4096
// The longest name a function has (funcs.MaxName).
#define MAX_NAME 64
// A buffer for arguments that grew past this is not kept.
#define KEEP (64 * 1024)

// A quick function's name to its number plus one. Made at module startup
// and only read afterwards, by every thread.
static HashTable quick;

// The buffer this thread packed its last call's arguments into, kept for
// the next: memory of the PHP request. A call takes it out of here while
// it packs, because packing an object runs PHP code (JsonSerializable),
// which can call a native function again, or suspend its fiber for
// another that does: that call finds none and packs into its own.
static __thread smart_str kept;

static smart_str take(void)
{
	smart_str buf = kept;
	kept.s = NULL;
	kept.a = 0;
	if (buf.s != NULL) {
		ZSTR_LEN(buf.s) = 0;
	}
	return buf;
}

static void give(smart_str *buf)
{
	if (kept.s == NULL && buf->s != NULL && buf->a <= KEEP) {
		kept = *buf;
	} else {
		smart_str_free(buf);
	}
}

static zend_class_entry *class_named(const char *name, size_t len)
{
	zend_string *str = zend_string_init(name, len, 0);
	zend_class_entry *ce = zend_lookup_class(str);
	zend_string_release(str);
	return ce;
}

// Throws the Cairo\NativeException of a failure: its kind, a zero byte and
// its message, len bytes.
static void throw_failure(const char *text, size_t len)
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
	zval ex, kind, message;
	if (object_init_ex(&ex, ce) == FAILURE) {
		return;
	}
	ZVAL_STRINGL(&kind, text, kind_len);
	if (end != NULL) {
		ZVAL_STRINGL(&message, end + 1, len - kind_len - 1);
	} else {
		ZVAL_EMPTY_STRING(&message);
	}
	zend_call_known_instance_method_with_2_params(ce->constructor, Z_OBJ(ex), NULL, &kind, &message);
	zval_ptr_dtor(&kind);
	zval_ptr_dtor(&message);
	if (EG(exception)) {
		zval_ptr_dtor(&ex);
		return;
	}
	zend_throw_exception_object(&ex);
}

// The answer of a call as the PHP value it stands for, or its exception.
static void answer(const cairo_native_call *call, const char *res, zval *return_value)
{
	static const char malformed[] = "internal\0cairo: malformed answer from Go";
	if (call->len < 0 || (res == call->room && call->len > call->size)) {
		throw_failure(malformed, sizeof(malformed) - 1);
	} else if (call->failed) {
		throw_failure(res, (size_t)call->len);
	} else if (call->len == 0) {
		RETVAL_NULL(); // a result of none
	} else if (cairo_wire_decode(res, (size_t)call->len, return_value) == FAILURE) {
		throw_failure(malformed, sizeof(malformed) - 1);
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
	zval *args = NULL, *more, none;
	uint32_t n_more;
	// As the method written in PHP took its arguments: null is no name,
	// also where types are not strict, and what comes after the two is
	// not looked at.
	if (ZEND_NUM_ARGS() > 0 && Z_TYPE_P(ZEND_CALL_ARG(execute_data, 1)) == IS_NULL) {
		zend_argument_type_error(1, "must be of type string, null given");
		RETURN_THROWS();
	}
	ZEND_PARSE_PARAMETERS_START(1, -1)
		Z_PARAM_STR(name)
		Z_PARAM_OPTIONAL
		Z_PARAM_ARRAY(args)
		Z_PARAM_VARIADIC('*', more, n_more)
	ZEND_PARSE_PARAMETERS_END();
	(void)more;
	(void)n_more;
	if (args == NULL) {
		ZVAL_EMPTY_ARRAY(&none);
		args = &none;
	}
	uintptr_t id = (uintptr_t)zend_hash_find_ptr(&quick, name);
	if (id == 0) {
		// A function that a fiber waits for, or no function at all:
		// Cairo\Native, the class this was called on, has the rest in PHP.
		zend_class_entry *native = zend_get_called_scope(execute_data);
		zend_function *later = native != NULL ? zend_hash_str_find_ptr(&native->function_table, ZEND_STRL("later")) : NULL;
		if (later == NULL) {
			native = class_named(ZEND_STRL("Cairo\\Native")); // called under the parent's own name
			later = native != NULL ? zend_hash_str_find_ptr(&native->function_table, ZEND_STRL("later")) : NULL;
		}
		if (later == NULL || !(later->common.fn_flags & ZEND_ACC_STATIC)) {
			if (!EG(exception)) {
				zend_throw_error(NULL, "Cairo\\Native: no Cairo\\Native::later() to call");
			}
			RETURN_THROWS();
		}
		zval params[2];
		ZVAL_STR(&params[0], name);
		ZVAL_COPY_VALUE(&params[1], args);
		zend_call_known_function(later, NULL, native, return_value, 2, params, NULL);
		return;
	}
	smart_str buf = take();
	if (cairo_wire_encode(Z_ARRVAL_P(args), &buf) == FAILURE) {
		give(&buf);
		RETURN_THROWS();
	}
	if (ZSTR_LEN(buf.s) > INT_MAX) {
		give(&buf);
		zend_value_error("Cairo\\Native::call(): the arguments are larger than 2 GB");
		RETURN_THROWS();
	}
	char room[ROOM];
	cairo_native_call call = {ZSTR_VAL(buf.s), (int)ZSTR_LEN(buf.s), room, (int)sizeof(room), 0, 0};
	char *far = goNativeQuick((int)id - 1, &call);
	give(&buf);
	if (far == NULL) {
		answer(&call, room, return_value);
		return;
	}
	// A long answer is C memory, which a fatal error on the way (it does
	// not fit in memory_limit) would leave behind.
	zend_try {
		answer(&call, far, return_value);
	} zend_catch {
		free(far);
		zend_bailout();
	} zend_end_try();
	free(far);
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
		zend_hash_str_add_ptr(&quick, name, (size_t)len, (void *)(uintptr_t)(i + 1));
	}
}

// The kept buffer is the request's memory: freed with it, while it is
// still there, and forgotten once it is gone.
static void native_request_shutdown(void)
{
	smart_str_free(&kept);
}

static void native_request_end(void)
{
	kept.s = NULL;
	kept.a = 0;
}

const cairo_extension cairo_native_quick = {
	.startup = native_startup,
	.request_shutdown = native_request_shutdown,
	.request_end = native_request_end,
};
