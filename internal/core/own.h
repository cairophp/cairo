// own.h: who owns what in Cairo's C, kept by the compiler.
//
// PHP counts its values by hand, and every mistake in that counting is a
// memory fault: a value freed twice, used after it was freed, counted where
// it has no count. A file that includes this header (last of its includes)
// cannot make those calls any more. It says what it owns, and four verbs do
// the rest:
//
//   drop    frees what a place holds and leaves the place empty
//   move    hands a value from one place to another; the first is empty after
//   share   gives a second place the same value, counted where it is counted
//   swap    exchanges two places
//
// A place is a local that owns (OWN_VAL, OWN_STR, OWN_MEM, ...), which is
// dropped at every way out of its block, or a slot that its container owns
// (a field, an element of a table, return_value). Every verb leaves each
// place with one owner and no freed value behind, and empties a place before
// it runs a destructor, so PHP code that the destructor runs finds nothing
// stale there.
//
// What the compiler refuses after this header (own_forbid.h has the list and
// says what to write instead): PHP's own free and count calls and the copies
// that count nothing, a copy of an owning local by any spelling, the inside
// of an owner, a place that takes a pointer nobody said is its own to free
// (str_new() and its kin name the function that made it), a write through a
// pointer that was borrowed (borrowed bytes are const, and a cast that drops
// const does not compile), an index that is known to be past the end, and a
// return of an owner's inside.
//
// What it checks as the code runs, always: every index into owned memory and
// every range written to it (own_mem.h). A wrong one ends the PHP request
// with a fatal error before any byte is touched.
//
// What is left: a pointer borrowed from a place (str_of(), a table's
// element) that code keeps in a variable of its own for longer than the
// place holds the value. The compiler does not follow a pointer. Inside one
// function GCC's analyzer does (test/own_analyzer_test.go runs it over every
// file on the layer), and past that it is the sanitizer's run.
//
// PHP's bailout (a fatal error) jumps over the frames it leaves, so no drop
// runs there, as no free did before: the request's memory goes as a whole.
#ifndef CAIRO_OWN_H
#define CAIRO_OWN_H

#include <limits.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <php.h>
#include <SAPI.h>
#include <zend_smart_str.h>

// Always inlined, with the headers of a debug PHP too, where
// zend_always_inline is a plain inline: the check of an index is proved
// away in its caller, which knows the count.
#define OWN_FN_ static inline __attribute__((always_inline))
#define OWN_AT_END_(fn) __attribute__((cleanup(fn)))
// A struct with a const member cannot be assigned: an owner is never copied.
#define OWN_NO_COPY_ const char own_no_copy_[0]

// A place takes a pointer that is its own to free only from a function that
// was said to return one. MAKES_STR(fn), FILLS_STR(fn), MAKES_LIBC(fn),
// MAKES_LIBC_ONE(fn), FILLS_LIBC(fn), MAKES_MEM(fn) and MAKES_OBJ(fn) say it, once for a
// function, and the words that take such a pointer name the function: with
// no such line for it, the name below is not declared and the compiler stops
// there. PHP's own are said here; a file says it of a function of Go's it
// calls or of one of its own, under a comment that begins "// unsafe:" (the
// claim is all the compiler has).
#define OWN_SAID_(what, fn) ((void)sizeof(what##_was_not_said_of_##fn))
#define MAKES_STR(fn) enum { MAKES_STR_was_not_said_of_##fn = 1 }
#define FILLS_STR(fn) enum { FILLS_STR_was_not_said_of_##fn = 1 }
#define MAKES_LIBC(fn) enum { MAKES_LIBC_was_not_said_of_##fn = 1 }
#define MAKES_LIBC_ONE(fn) enum { MAKES_LIBC_ONE_was_not_said_of_##fn = 1 }
#define MAKES_OBJ(fn) enum { MAKES_OBJ_was_not_said_of_##fn = 1 }
#define MAKES_MEM(fn) enum { MAKES_MEM_was_not_said_of_##fn = 1 }
#define FILLS_LIBC(fn) enum { FILLS_LIBC_was_not_said_of_##fn = 1 }

// ---- values (zval) ----------------------------------------------------------

typedef struct { zval own_z_; OWN_NO_COPY_; } own_val;

OWN_FN_ void own_val_end_(own_val *v) { i_zval_ptr_dtor(&v->own_z_); }
// OWN_VAL(v): a local that owns a PHP value. It starts empty.
#define OWN_VAL(name) own_val name OWN_AT_END_(own_val_end_) = {0}

OWN_FN_ zval *own_val_place_(own_val *v) { return &v->own_z_; }
OWN_FN_ zval *own_zval_place_(zval *z) { return z; }
#define OWN_VAL_PLACE_(x) _Generic((x), own_val *: own_val_place_, zval *: own_zval_place_)(x)

// The value of an owner, for code that reads it or fills it while it is
// empty. Borrowed: good for as long as the owner holds the value. Written so
// that both compilers see the address of a local in it: a function that
// returns it does not compile.
#define val_of(v) (&(*(v)).own_z_)

OWN_FN_ void own_val_drop_(zval *z)
{
	zval gone;
	ZVAL_COPY_VALUE(&gone, z);
	ZVAL_UNDEF(z);
	i_zval_ptr_dtor(&gone);
}
#define val_drop(place) own_val_drop_(OWN_VAL_PLACE_(place))

OWN_FN_ void own_val_move_(zval *to, zval *from)
{
	if (to == from) {
		return;
	}
	zval gone;
	ZVAL_COPY_VALUE(&gone, to);
	ZVAL_COPY_VALUE(to, from);
	ZVAL_UNDEF(from);
	i_zval_ptr_dtor(&gone);
}
#define val_move(to, from) own_val_move_(OWN_VAL_PLACE_(to), OWN_VAL_PLACE_(from))

// Never writes a count on what has none (a literal of a script, an interned
// string, an immutable array).
OWN_FN_ void own_val_share_(zval *to, zval *from)
{
	zval gone;
	ZVAL_COPY_VALUE(&gone, to);
	ZVAL_COPY(to, from);
	i_zval_ptr_dtor(&gone);
}
#define val_share(to, from) own_val_share_(OWN_VAL_PLACE_(to), OWN_VAL_PLACE_(from))

OWN_FN_ void own_val_swap_(zval *a, zval *b)
{
	zval tmp;
	ZVAL_COPY_VALUE(&tmp, a);
	ZVAL_COPY_VALUE(a, b);
	ZVAL_COPY_VALUE(b, &tmp);
}
#define val_swap(a, b) own_val_swap_(OWN_VAL_PLACE_(a), OWN_VAL_PLACE_(b))

static ZEND_COLD ZEND_NORETURN __attribute__((noinline, unused)) void own_fault_last_count_(void)
{
	zend_error_noreturn(E_ERROR, "cairo: C code let go of the last count of a value where nothing may be freed:"
		" stopped before the count was touched (a bug in Cairo, please report it)");
}

// A value that another place holds too leaves this one: its count is one
// less and nothing is freed, so no destructor runs and the collector is not
// asked. The drop for where no PHP code may run, the middle of a fiber
// switch. Checked in every build: the last count of a value is not let go
// of this way, which is a fatal error before the count is touched.
OWN_FN_ void own_val_unshare_(zval *z)
{
	if (Z_REFCOUNTED_P(z)) {
		zend_refcounted *counted = Z_COUNTED_P(z);
		if (UNEXPECTED(GC_REFCOUNT(counted) < 2)) {
			own_fault_last_count_();
		}
		GC_DELREF(counted);
	}
	ZVAL_UNDEF(z);
}
#define val_unshare(place) own_val_unshare_(OWN_VAL_PLACE_(place))

// A place for a function that writes its result without looking at what is
// there: dropped first.
OWN_FN_ zval *own_val_out_(zval *z)
{
	own_val_drop_(z);
	return z;
}
#define val_out(place) own_val_out_(OWN_VAL_PLACE_(place))

// ---- strings (zend_string) --------------------------------------------------

// str_slot: a field of a struct, or what a function fills for its caller,
// that owns a string or none. Only the verbs write it: a pointer assigned to
// it does not compile.
typedef struct { zend_string *own_s_; } str_slot;
typedef struct { str_slot own_slot_; OWN_NO_COPY_; } own_str;

OWN_FN_ void own_str_end_(own_str *s)
{
	if (s->own_slot_.own_s_ != NULL) {
		zend_string_release(s->own_slot_.own_s_);
	}
}
// OWN_STR(s): a local that owns a string, or none.
#define OWN_STR(name) own_str name OWN_AT_END_(own_str_end_) = {0}

OWN_FN_ zend_string **own_str_place_(own_str *s) { return &s->own_slot_.own_s_; }
OWN_FN_ zend_string **own_slot_place_(str_slot *s) { return &s->own_s_; }
OWN_FN_ zend_string **own_strp_place_(zend_string **s) { return s; }
#define OWN_STR_PLACE_(x) \
	_Generic((x), own_str *: own_str_place_, str_slot *: own_slot_place_, zend_string **: own_strp_place_)(x)

// Borrowed, and NULL while the place is empty. Its bytes are read only
// (ZSTR_VAL() is const in a file on the layer).
#define str_of(place) ((zend_string *)*OWN_STR_PLACE_(place))

OWN_FN_ void own_str_put_(zend_string **place, zend_string *owned)
{
	zend_string *gone = *place;
	*place = owned;
	if (gone != NULL) {
		zend_string_release(gone);
	}
}
#define str_drop(place) own_str_put_(OWN_STR_PLACE_(place), NULL)

// The place, emptied, for a function of the layer that fills a string of its
// caller's: its parameter is a str_slot *.
OWN_FN_ str_slot *own_str_out_(own_str *s)
{
	own_str_put_(&s->own_slot_.own_s_, NULL);
	return &s->own_slot_;
}
OWN_FN_ str_slot *own_slot_out_(str_slot *s)
{
	own_str_put_(&s->own_s_, NULL);
	return s;
}
#define str_out(place) _Generic((place), own_str *: own_str_out_, str_slot *: own_slot_out_)(place)

// The same for a function of PHP's that writes a zend_string * its caller
// is to release, and was said to (FILLS_STR).
OWN_FN_ zend_string **own_str_filled_(zend_string **place)
{
	own_str_put_(place, NULL);
	return place;
}
#define str_filled_by(place, filler) (OWN_SAID_(FILLS_STR, filler), own_str_filled_(OWN_STR_PLACE_(place)))

// The place owns what maker(...) returns: a function that was said to return
// a string for its caller to release (MAKES_STR). Never a string read out of
// a value, which is somebody else's: that one is shared (str_share()).
#define str_new(place, maker, ...) \
	(OWN_SAID_(MAKES_STR, maker), own_str_put_(OWN_STR_PLACE_(place), maker(__VA_ARGS__)))
MAKES_STR(zend_string_init);
MAKES_STR(zend_string_concat2);
MAKES_STR(zend_string_concat3);
MAKES_STR(zend_string_dup);
MAKES_STR(zend_string_tolower);
MAKES_STR(zval_get_string);
MAKES_STR(zval_try_get_string);
MAKES_STR(zend_strpprintf);
MAKES_STR(strpprintf);
MAKES_STR(zend_long_to_str);
MAKES_STR(zend_double_to_str);
MAKES_STR(smart_str_extract);
MAKES_STR(php_base64_encode);
MAKES_STR(php_base64_decode);
FILLS_STR(php_stream_xport_connect);

#define str_set(place, bytes, len) own_str_put_(OWN_STR_PLACE_(place), zend_string_init(bytes, len, 0))
#define str_set_lit(place, text) own_str_put_(OWN_STR_PLACE_(place), zend_string_init("" text, sizeof(text) - 1, 0))
// The string of any value, as PHP converts it.
#define str_set_from(place, zv) own_str_put_(OWN_STR_PLACE_(place), zval_get_string(zv))
OWN_FN_ zend_string *own_str_copy_(zend_string *from) { return zend_string_copy(from); }
#define str_share(place, from) own_str_put_(OWN_STR_PLACE_(place), own_str_copy_(from))

OWN_FN_ void own_str_move_(zend_string **to, zend_string **from)
{
	if (to == from) {
		return;
	}
	zend_string *moved = *from;
	*from = NULL;
	own_str_put_(to, moved);
}
#define str_move(to, from) own_str_move_(OWN_STR_PLACE_(to), OWN_STR_PLACE_(from))

// The string leaves its place for a field of PHP's that was never set, which
// then owns it. A field that holds something takes str_move().
OWN_FN_ __attribute__((warn_unused_result)) zend_string *own_str_give_(zend_string **from)
{
	zend_string *given = *from;
	*from = NULL;
	return given;
}
#define str_give(place) own_str_give_(OWN_STR_PLACE_(place))

// ---- a value takes a string, an array takes a value -------------------------

OWN_FN_ void own_val_set_str_(zval *to, zend_string **from)
{
	zval gone;
	ZVAL_COPY_VALUE(&gone, to);
	if (*from != NULL) {
		ZVAL_STR(to, *from);
		*from = NULL;
	} else {
		ZVAL_UNDEF(to);
	}
	i_zval_ptr_dtor(&gone);
}
// The string moves into the value.
#define val_set_str(to, from) own_val_set_str_(OWN_VAL_PLACE_(to), OWN_STR_PLACE_(from))

OWN_FN_ void own_val_set_str_shared_(zval *to, zend_string *from)
{
	zval gone;
	ZVAL_COPY_VALUE(&gone, to);
	ZVAL_STR_COPY(to, from);
	i_zval_ptr_dtor(&gone);
}
#define val_set_str_shared(to, from) own_val_set_str_shared_(OWN_VAL_PLACE_(to), from)

OWN_FN_ void own_arr_put_(zval *array, const char *key, size_t len, zval *from)
{
	zval moved;
	ZVAL_COPY_VALUE(&moved, from);
	ZVAL_UNDEF(from);
	add_assoc_zval_ex(array, key, len, &moved);
}
// The value moves into the array, under a key that is a literal, or under
// one that is computed (arr_put_key()).
#define arr_put(array, key, from) own_arr_put_(array, "" key, sizeof(key) - 1, OWN_VAL_PLACE_(from))
#define arr_put_key(array, key, len, from) own_arr_put_(array, key, len, OWN_VAL_PLACE_(from))

OWN_FN_ void own_arr_put_shared_(zval *array, const char *key, size_t len, zval *from)
{
	zval shared;
	ZVAL_COPY(&shared, from);
	add_assoc_zval_ex(array, key, len, &shared);
}
#define arr_put_shared(array, key, from) own_arr_put_shared_(array, "" key, sizeof(key) - 1, OWN_VAL_PLACE_(from))
#define arr_put_shared_key(array, key, len, from) own_arr_put_shared_(array, key, len, OWN_VAL_PLACE_(from))

OWN_FN_ void own_arr_put_shared_under_(zval *array, zend_string *key, zval *from)
{
	zval shared;
	ZVAL_COPY(&shared, from);
	zend_symtable_update(Z_ARRVAL_P(array), key, &shared);
}
// The same under a key that is a string of PHP's, which the array shares.
#define arr_put_shared_under(array, key, from) own_arr_put_shared_under_(array, key, OWN_VAL_PLACE_(from))

OWN_FN_ void own_arr_put_name_(zval *array, const char *name, size_t len, zval *from)
{
	zval moved;
	ZVAL_COPY_VALUE(&moved, from);
	ZVAL_UNDEF(from);
	zend_hash_str_update(Z_ARRVAL_P(array), name, len, &moved);
}
// The value moves into the array under a name that stays the string it is:
// one that reads as a number is not made that number, as the keys above are.
#define arr_put_name(array, name, len, from) own_arr_put_name_(array, name, len, OWN_VAL_PLACE_(from))

OWN_FN_ void own_arr_put_str_(zval *array, const char *key, size_t len, zend_string **from)
{
	if (*from != NULL) {
		add_assoc_str_ex(array, key, len, *from);
		*from = NULL;
	}
}
#define arr_put_str(array, key, from) own_arr_put_str_(array, "" key, sizeof(key) - 1, OWN_STR_PLACE_(from))
#define arr_put_str_key(array, key, len, from) own_arr_put_str_(array, key, len, OWN_STR_PLACE_(from))

OWN_FN_ void own_arr_push_(zval *array, zval *from)
{
	zval moved;
	ZVAL_COPY_VALUE(&moved, from);
	ZVAL_UNDEF(from);
	add_next_index_zval(array, &moved);
}
// The value moves to the end of the array.
#define arr_push(array, from) own_arr_push_(array, OWN_VAL_PLACE_(from))

// ---- objects and arrays that are held by their pointer ----------------------
// OWN_OBJ(o): a local that owns one count of an object, or none. A field
// that does is a zend_object *.

typedef struct { zend_object *own_o_; OWN_NO_COPY_; } own_obj;

OWN_FN_ void own_obj_put_(zend_object **place, zend_object *owned)
{
	zend_object *gone = *place;
	*place = owned;
	if (gone != NULL) {
		OBJ_RELEASE(gone);
	}
}
OWN_FN_ void own_obj_end_(own_obj *o) { own_obj_put_(&o->own_o_, NULL); }
#define OWN_OBJ(name) own_obj name OWN_AT_END_(own_obj_end_) = {0}

OWN_FN_ zend_object **own_obj_place_(own_obj *o) { return &o->own_o_; }
OWN_FN_ zend_object **own_objp_place_(zend_object **o) { return o; }
#define OWN_OBJ_PLACE_(x) _Generic((x), own_obj *: own_obj_place_, zend_object **: own_objp_place_)(x)

// Borrowed, and NULL while the place is empty.
#define obj_of(place) ((zend_object *)*OWN_OBJ_PLACE_(place))
#define obj_drop(place) own_obj_put_(OWN_OBJ_PLACE_(place), NULL)
OWN_FN_ zend_object *own_obj_counted_(zend_object *object)
{
	GC_ADDREF(object);
	return object;
}
#define obj_share(place, object) own_obj_put_(OWN_OBJ_PLACE_(place), own_obj_counted_(object))
// The place owns what maker(...) returns: a function that was said to return
// an object with a count for its caller (MAKES_OBJ), or NULL.
#define obj_new(place, maker, ...) \
	(OWN_SAID_(MAKES_OBJ, maker), own_obj_put_(OWN_OBJ_PLACE_(place), maker(__VA_ARGS__)))

// A resource that a field of PHP's holds the count of: given up, and the
// field is NULL. With its last count it leaves PHP's list and is destroyed.
OWN_FN_ void own_res_drop_(zend_resource **place)
{
	zend_resource *was = *place;
	*place = NULL;
	if (was != NULL) {
		zend_list_delete(was);
	}
}
#define res_drop(place) own_res_drop_(place)

OWN_FN_ void own_obj_move_(zend_object **to, zend_object **from)
{
	if (to == from) {
		return;
	}
	zend_object *moved = *from;
	*from = NULL;
	own_obj_put_(to, moved);
}
#define obj_move(to, from) own_obj_move_(OWN_OBJ_PLACE_(to), OWN_OBJ_PLACE_(from))

OWN_FN_ void own_val_set_obj_(zval *to, zend_object **from)
{
	zval gone;
	ZVAL_COPY_VALUE(&gone, to);
	if (*from != NULL) {
		ZVAL_OBJ(to, *from);
		*from = NULL;
	} else {
		ZVAL_UNDEF(to);
	}
	i_zval_ptr_dtor(&gone);
}
// The object moves into the value. One that stays where it is goes in with
// PHP's ZVAL_OBJ_COPY(), which counts.
#define val_set_obj(to, from) own_val_set_obj_(OWN_VAL_PLACE_(to), OWN_OBJ_PLACE_(from))

// OWN_ARR(a): a local that owns one count of a PHP array, or none.
typedef struct { zend_array *own_a_; OWN_NO_COPY_; } own_arr;

OWN_FN_ void own_arr_set_(zend_array **place, zend_array *owned)
{
	zend_array *gone = *place;
	*place = owned;
	if (gone != NULL) {
		zend_array_release(gone);
	}
}
OWN_FN_ void own_arr_end_(own_arr *a) { own_arr_set_(&a->own_a_, NULL); }
#define OWN_ARR(name) own_arr name OWN_AT_END_(own_arr_end_) = {0}

OWN_FN_ zend_array **own_arr_place_(own_arr *a) { return &a->own_a_; }
OWN_FN_ zend_array **own_arrp_place_(zend_array **a) { return a; }
#define OWN_ARR_PLACE_(x) _Generic((x), own_arr *: own_arr_place_, zend_array **: own_arrp_place_)(x)

// Borrowed, and NULL while the place is empty.
#define arr_of(place) ((zend_array *)*OWN_ARR_PLACE_(place))
#define arr_drop(place) own_arr_set_(OWN_ARR_PLACE_(place), NULL)
// A new empty array, or an array's own copy of another's elements.
#define arr_new(place) own_arr_set_(OWN_ARR_PLACE_(place), zend_new_array(0))
#define arr_copy(place, from) own_arr_set_(OWN_ARR_PLACE_(place), zend_array_dup(from))

OWN_FN_ void own_val_set_arr_(zval *to, zend_array **from)
{
	zval gone;
	ZVAL_COPY_VALUE(&gone, to);
	if (*from != NULL) {
		Z_ARR_P(to) = *from;
		// An immutable array has no count, and its value says so.
		Z_TYPE_INFO_P(to) = (GC_FLAGS(*from) & GC_IMMUTABLE) ? IS_ARRAY : IS_ARRAY_EX;
		*from = NULL;
	} else {
		ZVAL_UNDEF(to);
	}
	i_zval_ptr_dtor(&gone);
}
// The array moves into the value.
#define val_set_arr(to, from) own_val_set_arr_(OWN_VAL_PLACE_(to), OWN_ARR_PLACE_(from))

// ---- tables that are no PHP value (HashTable) -------------------------------
// A table of the thread's or of a struct, with no count: its one owner makes
// it and ends it. A HashTable * owns one that was allocated; a HashTable is
// one in place.

OWN_FN_ void own_table_drop_(HashTable **place)
{
	HashTable *gone = *place;
	*place = NULL;
	if (gone != NULL) {
		zend_hash_destroy(gone);
		FREE_HASHTABLE(gone);
	}
}
#define table_drop(place) own_table_drop_(place)

OWN_FN_ void own_table_new_(HashTable **place, uint32_t size, dtor_func_t dtor)
{
	own_table_drop_(place);
	HashTable *made;
	ALLOC_HASHTABLE(made);
	zend_hash_init(made, size, NULL, dtor, 0);
	*place = made;
}
// A new table of the request's memory in the place, whose old one is dropped.
#define table_new(place, size, dtor) own_table_new_(place, size, dtor)

// Ends a table in place that zend_hash_init() started, and leaves an empty
// one there: ended twice, or used again, it is a table.
OWN_FN_ void own_table_end_(HashTable *table)
{
	dtor_func_t dtor = table->pDestructor;
	bool persistent = (GC_FLAGS(table) & IS_ARRAY_PERSISTENT) != 0;
	zend_hash_destroy(table);
	zend_hash_init(table, 0, NULL, dtor, persistent);
}
#define table_end(table) own_table_end_(table)

// own_forbid.h takes PHP's counting macros away, and with them every macro
// of PHP's that is written with one. Those that only make a new value in an
// empty place, or give a value its own copy of an array, stay what they are:
// these are behind them. A macro that is not here does not compile in a file
// on the layer, and gets its word when the first file needs it.
OWN_FN_ void own_val_new_bytes_(zval *z, const char *bytes, size_t len) { ZVAL_STRINGL(z, bytes, len); }
OWN_FN_ void own_val_new_text_(zval *z, const char *text) { ZVAL_STRINGL(z, text, strlen(text)); }
OWN_FN_ void own_val_new_bytes_fast_(zval *z, const char *bytes, size_t len) { ZVAL_STRINGL_FAST(z, bytes, len); }
OWN_FN_ void own_val_new_object_(zval *z, zend_object *object) { ZVAL_OBJ_COPY(z, object); }
OWN_FN_ void own_val_new_empty_string_(zval *z) { ZVAL_EMPTY_STRING(z); }
OWN_FN_ void own_val_new_char_(zval *z, char c) { ZVAL_CHAR(z, c); }
// PHP's one empty array, which is const and has no count.
OWN_FN_ void own_val_new_empty_array_(zval *z) { ZVAL_EMPTY_ARRAY(z); }
// Every Z_PARAM_* is written with it, for an argument it is told to separate.
OWN_FN_ void own_separate_array_(zval *z) { SEPARATE_ARRAY(z); }
// A new array in a place that holds nothing (a macro up to PHP 8.4).
OWN_FN_ void own_array_init_(zval *z) { array_init(z); }
OWN_FN_ void own_array_init_size_(zval *z, uint32_t size) { array_init_size(z, size); }
// A stream that PHP code is to have: the value takes it over, as PHP has it.
OWN_FN_ void own_stream_to_zval_(php_stream *stream, zval *z) { php_stream_to_zval(stream, z); }
// The table that zend_get_properties_for() answered, let go of as PHP says
// to (a macro up to PHP 8.5, with a count by hand up to 8.4).
OWN_FN_ void own_release_properties_(HashTable *props) { zend_release_properties(props); }

#include "own_mem.h"
#include "own_walk.h"

// ---- text that is built (smart_str) -----------------------------------------

typedef struct { smart_str own_t_; OWN_NO_COPY_; } own_text;
// text_slot: built text that is a field of a struct. What owns the struct
// lets go of it with text_drop() before the struct goes.
typedef struct { smart_str own_t_; } text_slot;

OWN_FN_ void own_text_end_(own_text *t) { smart_str_free(&t->own_t_); }
#define OWN_TEXT(name) own_text name OWN_AT_END_(own_text_end_) = {0}
// For PHP's smart_str_*, which grow it as they write. Of an OWN_TEXT or of
// a text_slot: the one member name is all that the two share.
#define text_of(t) (&(*(t)).own_t_)

OWN_FN_ char *own_text_bytes_(smart_str *t)
{
	static char none[1];
	return t->s != NULL ? t->s->val : none;
}
OWN_FN_ __attribute__((warn_unused_result)) size_t own_text_len_(smart_str *t)
{
	return t->s != NULL ? ZSTR_LEN(t->s) : 0;
}
OWN_FN_ __attribute__((warn_unused_result)) int own_text_int_len_(smart_str *t)
{
	size_t len = own_text_len_(t);
	if (UNEXPECTED(len > INT_MAX)) {
		own_fault_past_(len, INT_MAX);
	}
	return (int)len;
}
// What was built, as the two arguments of a function that takes bytes and
// their length. Text that is still empty is "" and 0. text_span_int() is for
// a function whose length is an int (Go's): longer text is refused, not cut.
#define text_span(t) own_text_bytes_(text_of(t)), own_text_len_(text_of(t))
#define text_span_int(t) own_text_bytes_(text_of(t)), own_text_int_len_(text_of(t))
// How many bytes were built so far.
#define text_len(t) own_text_len_(text_of(t))
OWN_FN_ char *own_text_piece_(smart_str *t, size_t at, size_t len)
{
	size_t built = own_text_len_(t);
	if (UNEXPECTED(at > built || len > built - at)) {
		own_fault_past_(at + len, built);
	}
	if (UNEXPECTED(len > INT_MAX)) {
		own_fault_past_(len, INT_MAX);
	}
	return own_text_bytes_(t) + at;
}
// `len` bytes of what was built, from byte `at` on, as the two arguments of
// a function whose length is an int: checked against what was built. The
// length is a variable, because it is read for the check and for the
// argument: an expression that counts is no variable and does not compile.
#define text_piece_int(t, at, len) own_text_piece_(text_of(t), (at), *&(len)), (int)*&(len)

OWN_FN_ void own_text_overwrite_(smart_str *t, size_t at, const void *from, size_t n)
{
	size_t built = own_text_len_(t);
	if (UNEXPECTED(at > built || n > built - at)) {
		own_fault_past_(at + n, built);
	}
	memcpy(own_text_bytes_(t) + at, from, n);
}
// Bytes written over what a field of PHP's has built, from byte `at` on (a
// count that is known once what it counts is written): checked against what
// was built.
#define text_overwrite_at(field, at, from, n) own_text_overwrite_(field, at, from, n)

OWN_FN_ void own_text_drop_(smart_str *t) { smart_str_free(t); }
// Lets go of what was built: the place is empty and can be built in again.
#define text_drop(t) own_text_drop_(text_of(t))

// Built text in a field of PHP's own (a smart_str in an extension's
// globals), by the field's address: dropped, and moved from one such field
// to another, which lets go of what it had and leaves the first empty.
#define text_drop_at(field) own_text_drop_(field)
OWN_FN_ void own_text_move_(smart_str *to, smart_str *from)
{
	if (to != from) {
		smart_str moved = *from;
		*from = (smart_str){0};
		smart_str_free(to);
		*to = moved;
	}
}
#define text_move_at(to, from) own_text_move_(to, from)

// ---- a call into PHP --------------------------------------------------------
// OWN_ARGS(args, n): the n arguments of a call, each empty until it is set
// (through arg()) and all dropped with the block.

#define OWN_ARGS_END_(n) \
	OWN_FN_ void own_args_end_##n(void *owner) \
	{ \
		zval *v = owner; \
		for (int i = 0; i < n; i++) { \
			i_zval_ptr_dtor(&v[i]); \
		} \
	}
OWN_ARGS_END_(1) OWN_ARGS_END_(2) OWN_ARGS_END_(3) OWN_ARGS_END_(4)
OWN_ARGS_END_(5) OWN_ARGS_END_(6) OWN_ARGS_END_(7) OWN_ARGS_END_(8)

#define OWN_ARGS(name, count) \
	struct { zval own_v_[count]; OWN_NO_COPY_; } name OWN_AT_END_(own_args_end_##count) = {0}
#define OWN_ARGS_COUNT_(name) (sizeof((name).own_v_) / sizeof(zval))
// The place of argument i. An i past the count does not compile.
#define arg(name, i) \
	(&(name).own_v_[({ _Static_assert((i) < OWN_ARGS_COUNT_(name), "own.h: the call has no such argument"); (i); })])

OWN_FN_ bool own_call_(const char *function, size_t len, uint32_t n, zval *args, zval *result)
{
	zval name;
	own_val_drop_(result);
	ZVAL_STRINGL(&name, function, len);
	zend_result rc = call_user_function(NULL, NULL, &name, result, n, args);
	zval_ptr_dtor_str(&name);
	return rc == SUCCESS && EG(exception) == NULL;
}
// Calls a PHP function by its name. true: it returned, and threw nothing.
#define own_call(function, args, result) \
	own_call_("" function, sizeof(function) - 1, OWN_ARGS_COUNT_(args), (args).own_v_, OWN_VAL_PLACE_(result))
// The same for a function that takes no argument.
#define own_call_no_args(function, result) \
	own_call_("" function, sizeof(function) - 1, 0, NULL, OWN_VAL_PLACE_(result))

OWN_FN_ bool own_call_known_(zend_function *fn, zend_object *object, uint32_t n, zval *args, zval *result)
{
	own_val_drop_(result);
	zend_call_known_function(fn, object, object != NULL ? object->ce : fn->common.scope, result, n, args, NULL);
	return EG(exception) == NULL;
}
// Calls a function that was looked up before, on an object or on none.
#define own_call_known(fn, object, args, result) \
	own_call_known_(fn, object, OWN_ARGS_COUNT_(args), (args).own_v_, OWN_VAL_PLACE_(result))

// An argument of an internal function's call that is only read, counted
// from 1 and checked against how many the call has. PHP's ZEND_CALL_ARG() is
// for a call that its code may write, and takes the const off one that it
// may not.
OWN_FN_ const zval *own_call_arg_(const zend_execute_data *call, uint32_t n)
{
	if (UNEXPECTED(n - 1 >= ZEND_CALL_NUM_ARGS(call))) {
		own_fault_past_(n, ZEND_CALL_NUM_ARGS(call));
	}
	return ZEND_CALL_ARG((zend_execute_data *)(uintptr_t)call, n);
}
#define call_arg(call, n) own_call_arg_(call, n)

// ---- a thread's pointer into the PHP request --------------------------------
// REQUEST_PTR(type, name): a variable of the thread that points into the
// memory of its PHP request. One thread runs many PHP requests in a row in
// classic mode, and PHP frees a request's memory when it ends: the layer
// sets every such variable to zero then (own_request_ended(), which
// cairo_request_ended() calls), so none is left to remember by hand.
// REQUEST_LIST(type, name) is a list of the thread's (own_mem.h) in that
// memory, forgotten the same way, REQUEST_VALS(name, count) are values of the
// thread's that hold what is in that memory (each is a place for the verbs,
// and empty again then: not dropped, the memory is gone), REQUEST_TEXT(name)
// is text of the thread's that is built in that memory (a text_slot, empty
// again then), REQUEST_FLAG(name) is a bool that says something of that
// request, false again then, and REQUEST_STRUCTS(type, name, count) are
// structs of the thread's whose fields are lists and pointers in that memory
// and what goes with them, all zero again then.

typedef void (*own_forget_fn)(void);
#define OWN_FORGOTTEN_(name) \
	static const own_forget_fn name##_entry_ \
		__attribute__((used, retain, section("cairo_request_ptrs"))) = name##_forget_
#define REQUEST_PTR(type, name) \
	static __thread type name; \
	static void name##_forget_(void) { name = 0; } \
	OWN_FORGOTTEN_(name)
#define REQUEST_LIST(type, name) \
	static __thread LIST(type) name; \
	static void name##_forget_(void) { memset(&name, 0, sizeof(name)); } \
	OWN_FORGOTTEN_(name)
#define REQUEST_VALS(name, count) REQUEST_STRUCTS(zval, name, count)
#define REQUEST_FLAG(name) REQUEST_PTR(bool, name)
#define REQUEST_STRUCTS(type, name, count) \
	static __thread type name[count]; \
	static void name##_forget_(void) { memset(name, 0, sizeof(name)); } \
	OWN_FORGOTTEN_(name)
#define REQUEST_TEXT(name) \
	static __thread text_slot name; \
	static void name##_forget_(void) { memset(&name, 0, sizeof(name)); } \
	OWN_FORGOTTEN_(name)

// What the request's end does for one of them, ahead of it: a request that
// shuts down after a fatal error has its memory dropped as it is, and the
// code that still runs then must find nothing of it.
#define request_forget(name) name##_forget_()

extern const own_forget_fn __start_cairo_request_ptrs[] __attribute__((weak, visibility("hidden")));
extern const own_forget_fn __stop_cairo_request_ptrs[] __attribute__((weak, visibility("hidden")));

OWN_FN_ void own_request_ended(void)
{
	for (const own_forget_fn *f = __start_cairo_request_ptrs; f < __stop_cairo_request_ptrs; f++) {
		(*f)();
	}
}

// ---- what the layer has no word for -----------------------------------------
// As `unsafe` in Rust: a call under a name that says so, for what the layer
// cannot check. Each use has a comment above it that begins "// unsafe:" and
// says why it is right, and the tests count them (test/own_test.go).

// The same pointer without its const, for a function of PHP's or of a
// library that takes `char *` and was read to only read.
#define unsafe_not_const(pointer) ((void *)(uintptr_t)(const void *)(pointer))

#include "own_forbid.h"

#endif
