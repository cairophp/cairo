// own_forbid.h: PHP's own calls for what own.h does, taken out of the file
// that includes it. Each is a macro from here on, so a use of the call, and
// of any macro of PHP's that is made of it, stops the compiler with what to
// write instead. A name with no argument list (a destructor handed to a
// table) is no call and compiles.
#ifndef CAIRO_OWN_FORBID_H
#define CAIRO_OWN_FORBID_H

#define OWN_FORBID_(call, instead) ({ _Static_assert(0, "own.h: no " call "() here, " instead); })


#undef zval_ptr_dtor
#define zval_ptr_dtor(...) OWN_FORBID_("zval_ptr_dtor", "a value is dropped by its place: val_drop(), or an OWN_VAL")
#undef zval_ptr_dtor_nogc
#define zval_ptr_dtor_nogc(...) OWN_FORBID_("zval_ptr_dtor_nogc", "a value is dropped by its place: val_drop(), or an OWN_VAL")
#undef zval_ptr_dtor_str
#define zval_ptr_dtor_str(...) OWN_FORBID_("zval_ptr_dtor_str", "a value is dropped by its place: val_drop(), or an OWN_VAL")
#undef zval_dtor
#define zval_dtor(...) OWN_FORBID_("zval_dtor", "a value is dropped by its place: val_drop(), or an OWN_VAL")
#undef zval_internal_ptr_dtor
#define zval_internal_ptr_dtor(...) OWN_FORBID_("zval_internal_ptr_dtor", "a value is dropped by its place: val_drop(), or an OWN_VAL")
#undef zval_internal_dtor
#define zval_internal_dtor(...) OWN_FORBID_("zval_internal_dtor", "a value is dropped by its place: val_drop(), or an OWN_VAL")
#undef i_zval_ptr_dtor
#define i_zval_ptr_dtor(...) OWN_FORBID_("i_zval_ptr_dtor", "a value is dropped by its place: val_drop(), or an OWN_VAL")
#undef zval_ptr_dtor_no_gc
#define zval_ptr_dtor_no_gc(...) OWN_FORBID_("zval_ptr_dtor_no_gc", "a value is dropped by its place: val_drop(), or an OWN_VAL")

#undef ZVAL_COPY_VALUE
#define ZVAL_COPY_VALUE(...) OWN_FORBID_("ZVAL_COPY_VALUE", "a copy that counts nothing makes two owners: val_move() or val_share()")
#undef ZVAL_COPY_VALUE_PROP
#define ZVAL_COPY_VALUE_PROP(...) OWN_FORBID_("ZVAL_COPY_VALUE_PROP", "a copy that counts nothing makes two owners: val_move() or val_share()")
#undef ZVAL_COPY
#define ZVAL_COPY(...) OWN_FORBID_("ZVAL_COPY", "a copy that counts nothing makes two owners: val_move() or val_share()")
#undef ZVAL_DUP
#define ZVAL_DUP(...) OWN_FORBID_("ZVAL_DUP", "a copy that counts nothing makes two owners: val_move() or val_share()")
#undef ZVAL_COPY_DEREF
#define ZVAL_COPY_DEREF(...) OWN_FORBID_("ZVAL_COPY_DEREF", "a copy that counts nothing makes two owners: val_move() or val_share()")
#undef ZVAL_COPY_OR_DUP
#define ZVAL_COPY_OR_DUP(...) OWN_FORBID_("ZVAL_COPY_OR_DUP", "a copy that counts nothing makes two owners: val_move() or val_share()")
#undef RETURN_COPY_VALUE
#define RETURN_COPY_VALUE(...) OWN_FORBID_("RETURN_COPY_VALUE", "a copy that counts nothing makes two owners: val_move() or val_share()")
#undef RETVAL_COPY_VALUE
#define RETVAL_COPY_VALUE(...) OWN_FORBID_("RETVAL_COPY_VALUE", "a copy that counts nothing makes two owners: val_move() or val_share()")
#undef RETURN_COPY
#define RETURN_COPY(...) OWN_FORBID_("RETURN_COPY", "a copy that counts nothing makes two owners: val_move() or val_share()")
#undef RETVAL_COPY
#define RETVAL_COPY(...) OWN_FORBID_("RETVAL_COPY", "a copy that counts nothing makes two owners: val_move() or val_share()")
#undef RETURN_ZVAL
#define RETURN_ZVAL(...) OWN_FORBID_("RETURN_ZVAL", "a copy that counts nothing makes two owners: val_move() or val_share()")
#undef RETVAL_ZVAL
#define RETVAL_ZVAL(...) OWN_FORBID_("RETVAL_ZVAL", "a copy that counts nothing makes two owners: val_move() or val_share()")
#undef RETURN_COPY_DEREF
#define RETURN_COPY_DEREF(...) OWN_FORBID_("RETURN_COPY_DEREF", "a copy that counts nothing makes two owners: val_move() or val_share()")
#undef RETVAL_COPY_DEREF
#define RETVAL_COPY_DEREF(...) OWN_FORBID_("RETVAL_COPY_DEREF", "a copy that counts nothing makes two owners: val_move() or val_share()")

#undef GC_ADDREF
#define GC_ADDREF(...) OWN_FORBID_("GC_ADDREF", "counts are the layer's: val_share(), str_share()")
#undef GC_DELREF
#define GC_DELREF(...) OWN_FORBID_("GC_DELREF", "counts are the layer's: val_share(), str_share()")
#undef GC_TRY_ADDREF
#define GC_TRY_ADDREF(...) OWN_FORBID_("GC_TRY_ADDREF", "counts are the layer's: val_share(), str_share()")
#undef GC_TRY_DELREF
#define GC_TRY_DELREF(...) OWN_FORBID_("GC_TRY_DELREF", "counts are the layer's: val_share(), str_share()")
#undef GC_ADDREF_EX
#define GC_ADDREF_EX(...) OWN_FORBID_("GC_ADDREF_EX", "counts are the layer's: val_share(), str_share()")
#undef GC_DELREF_EX
#define GC_DELREF_EX(...) OWN_FORBID_("GC_DELREF_EX", "counts are the layer's: val_share(), str_share()")
#undef GC_SET_REFCOUNT
#define GC_SET_REFCOUNT(...) OWN_FORBID_("GC_SET_REFCOUNT", "counts are the layer's: val_share(), str_share()")
#undef Z_ADDREF
#define Z_ADDREF(...) OWN_FORBID_("Z_ADDREF", "counts are the layer's: val_share(), str_share()")
#undef Z_ADDREF_P
#define Z_ADDREF_P(...) OWN_FORBID_("Z_ADDREF_P", "counts are the layer's: val_share(), str_share()")
#undef Z_DELREF
#define Z_DELREF(...) OWN_FORBID_("Z_DELREF", "counts are the layer's: val_share(), str_share()")
#undef Z_DELREF_P
#define Z_DELREF_P(...) OWN_FORBID_("Z_DELREF_P", "counts are the layer's: val_share(), str_share()")
#undef Z_TRY_ADDREF
#define Z_TRY_ADDREF(...) OWN_FORBID_("Z_TRY_ADDREF", "counts are the layer's: val_share(), str_share()")
#undef Z_TRY_ADDREF_P
#define Z_TRY_ADDREF_P(...) OWN_FORBID_("Z_TRY_ADDREF_P", "counts are the layer's: val_share(), str_share()")
#undef Z_TRY_DELREF
#define Z_TRY_DELREF(...) OWN_FORBID_("Z_TRY_DELREF", "counts are the layer's: val_share(), str_share()")
#undef Z_TRY_DELREF_P
#define Z_TRY_DELREF_P(...) OWN_FORBID_("Z_TRY_DELREF_P", "counts are the layer's: val_share(), str_share()")
#undef Z_SET_REFCOUNT
#define Z_SET_REFCOUNT(...) OWN_FORBID_("Z_SET_REFCOUNT", "counts are the layer's: val_share(), str_share()")
#undef Z_SET_REFCOUNT_P
#define Z_SET_REFCOUNT_P(...) OWN_FORBID_("Z_SET_REFCOUNT_P", "counts are the layer's: val_share(), str_share()")
#undef zval_addref_p
#define zval_addref_p(...) OWN_FORBID_("zval_addref_p", "counts are the layer's: val_share(), str_share()")
#undef zval_delref_p
#define zval_delref_p(...) OWN_FORBID_("zval_delref_p", "counts are the layer's: val_share(), str_share()")
#undef zend_gc_addref
#define zend_gc_addref(...) OWN_FORBID_("zend_gc_addref", "counts are the layer's: val_share(), str_share()")
#undef zend_gc_delref
#define zend_gc_delref(...) OWN_FORBID_("zend_gc_delref", "counts are the layer's: val_share(), str_share()")

#undef zend_string_release
#define zend_string_release(...) OWN_FORBID_("zend_string_release", "a string is dropped or shared by its place: str_drop(), str_share(), or an OWN_STR")
#undef zend_string_release_ex
#define zend_string_release_ex(...) OWN_FORBID_("zend_string_release_ex", "a string is dropped or shared by its place: str_drop(), str_share(), or an OWN_STR")
#undef zend_string_free
#define zend_string_free(...) OWN_FORBID_("zend_string_free", "a string is dropped or shared by its place: str_drop(), str_share(), or an OWN_STR")
#undef zend_string_efree
#define zend_string_efree(...) OWN_FORBID_("zend_string_efree", "a string is dropped or shared by its place: str_drop(), str_share(), or an OWN_STR")
#undef zend_string_addref
#define zend_string_addref(...) OWN_FORBID_("zend_string_addref", "a string is dropped or shared by its place: str_drop(), str_share(), or an OWN_STR")
#undef zend_string_delref
#define zend_string_delref(...) OWN_FORBID_("zend_string_delref", "a string is dropped or shared by its place: str_drop(), str_share(), or an OWN_STR")
#undef zend_string_copy
#define zend_string_copy(...) OWN_FORBID_("zend_string_copy", "a string is dropped or shared by its place: str_drop(), str_share(), or an OWN_STR")
#undef zend_tmp_string_release
#define zend_tmp_string_release(...) OWN_FORBID_("zend_tmp_string_release", "a string is dropped or shared by its place: str_drop(), str_share(), or an OWN_STR")

#undef ZVAL_STR
#define ZVAL_STR(...) OWN_FORBID_("ZVAL_STR", "a value takes a string with val_set_str() or val_set_str_shared()")
#undef ZVAL_NEW_STR
#define ZVAL_NEW_STR(...) OWN_FORBID_("ZVAL_NEW_STR", "a value takes a string with val_set_str() or val_set_str_shared()")
#undef ZVAL_STR_COPY
#define ZVAL_STR_COPY(...) OWN_FORBID_("ZVAL_STR_COPY", "a value takes a string with val_set_str() or val_set_str_shared()")
#undef RETURN_STR
#define RETURN_STR(...) OWN_FORBID_("RETURN_STR", "a value takes a string with val_set_str() or val_set_str_shared()")
#undef RETVAL_STR
#define RETVAL_STR(...) OWN_FORBID_("RETVAL_STR", "a value takes a string with val_set_str() or val_set_str_shared()")
#undef RETURN_NEW_STR
#define RETURN_NEW_STR(...) OWN_FORBID_("RETURN_NEW_STR", "a value takes a string with val_set_str() or val_set_str_shared()")
#undef RETVAL_NEW_STR
#define RETVAL_NEW_STR(...) OWN_FORBID_("RETVAL_NEW_STR", "a value takes a string with val_set_str() or val_set_str_shared()")
#undef RETURN_STR_COPY
#define RETURN_STR_COPY(...) OWN_FORBID_("RETURN_STR_COPY", "a value takes a string with val_set_str() or val_set_str_shared()")
#undef RETVAL_STR_COPY
#define RETVAL_STR_COPY(...) OWN_FORBID_("RETVAL_STR_COPY", "a value takes a string with val_set_str() or val_set_str_shared()")

#undef add_assoc_zval
#define add_assoc_zval(...) OWN_FORBID_("add_assoc_zval", "an array takes a value with arr_put() or arr_put_shared(), a string with arr_put_str()")
#undef add_assoc_zval_ex
#define add_assoc_zval_ex(...) OWN_FORBID_("add_assoc_zval_ex", "an array takes a value with arr_put() or arr_put_shared(), a string with arr_put_str()")
#undef add_index_zval
#define add_index_zval(...) OWN_FORBID_("add_index_zval", "an array takes a value with arr_put() or arr_put_shared(), a string with arr_put_str()")
#undef add_next_index_zval
#define add_next_index_zval(...) OWN_FORBID_("add_next_index_zval", "an array takes a value with arr_put() or arr_put_shared(), a string with arr_put_str()")
#undef add_assoc_str
#define add_assoc_str(...) OWN_FORBID_("add_assoc_str", "an array takes a value with arr_put() or arr_put_shared(), a string with arr_put_str()")
#undef add_assoc_str_ex
#define add_assoc_str_ex(...) OWN_FORBID_("add_assoc_str_ex", "an array takes a value with arr_put() or arr_put_shared(), a string with arr_put_str()")
#undef add_index_str
#define add_index_str(...) OWN_FORBID_("add_index_str", "an array takes a value with arr_put() or arr_put_shared(), a string with arr_put_str()")
#undef add_next_index_str
#define add_next_index_str(...) OWN_FORBID_("add_next_index_str", "an array takes a value with arr_put() or arr_put_shared(), a string with arr_put_str()")

#undef efree
#define efree(...) OWN_FORBID_("efree", "memory is freed by its owner: OWN_MEM, OWN_LIBC, or mem_drop() of a field")
#undef efree_size
#define efree_size(...) OWN_FORBID_("efree_size", "memory is freed by its owner: OWN_MEM, OWN_LIBC, or mem_drop() of a field")
#undef efree_large
#define efree_large(...) OWN_FORBID_("efree_large", "memory is freed by its owner: OWN_MEM, OWN_LIBC, or mem_drop() of a field")
#undef pefree
#define pefree(...) OWN_FORBID_("pefree", "memory is freed by its owner: OWN_MEM, OWN_LIBC, mem_drop() of a field of the request's, or mem_drop_persistent() of one of the process's")
#undef pefree_size
#define pefree_size(...) OWN_FORBID_("pefree_size", "memory is freed by its owner: OWN_MEM, OWN_LIBC, mem_drop() of a field of the request's, or mem_drop_persistent() of one of the process's")
#undef free
#define free(...) OWN_FORBID_("free", "memory is freed by its owner: OWN_MEM, OWN_LIBC, mem_drop() of a field, or libc_drop() of a slot of libc's")
#undef malloc
#define malloc(...) OWN_FORBID_("malloc", "libc's memory is asked for by its owner: libc_one(), libc_mem_new(), libc_list_push()")
#undef calloc
#define calloc(...) OWN_FORBID_("calloc", "libc's memory is asked for by its owner: libc_one(), libc_mem_new(), libc_list_push()")
#undef strdup
#define strdup(...) OWN_FORBID_("strdup", "libc's memory is asked for by its owner: libc_one(), libc_mem_new(), libc_list_push()")
#undef strndup
#define strndup(...) OWN_FORBID_("strndup", "libc's memory is asked for by its owner: libc_one(), libc_mem_new(), libc_list_push()")
#undef pemalloc
#define pemalloc(...) OWN_FORBID_("pemalloc", "memory is asked for by its owner: mem_new() for the request's, libc_one() or libc_mem_new() for the process's")
#undef safe_pemalloc
#define safe_pemalloc(...) OWN_FORBID_("safe_pemalloc", "memory is asked for by its owner: mem_new() for the request's, libc_one() or libc_mem_new() for the process's")
#undef pecalloc
#define pecalloc(...) OWN_FORBID_("pecalloc", "memory is asked for by its owner: mem_new() for the request's, libc_one() or libc_mem_new() for the process's")
#undef pestrdup
#define pestrdup(...) OWN_FORBID_("pestrdup", "memory is asked for by its owner: mem_new() for the request's, libc_one() or libc_mem_new() for the process's")
#undef pestrndup
#define pestrndup(...) OWN_FORBID_("pestrndup", "memory is asked for by its owner: mem_new() for the request's, libc_one() or libc_mem_new() for the process's")
#define __zend_malloc(...) OWN_FORBID_("__zend_malloc", "memory is asked for by its owner: mem_new() for the request's, libc_one() or libc_mem_new() for the process's")
#define __zend_calloc(...) OWN_FORBID_("__zend_calloc", "memory is asked for by its owner: mem_new() for the request's, libc_one() or libc_mem_new() for the process's")
#define zend_strndup(...) OWN_FORBID_("zend_strndup", "memory is asked for by its owner: mem_new() for the request's, libc_one() or libc_mem_new() for the process's")
#define __zend_strdup(...) OWN_FORBID_("__zend_strdup", "memory is asked for by its owner: mem_new() for the request's, libc_one() or libc_mem_new() for the process's")
#undef erealloc
#define erealloc(...) OWN_FORBID_("erealloc", "memory grows through its owner: mem_grow(), list_push(), buf_grow()")
#undef erealloc2
#define erealloc2(...) OWN_FORBID_("erealloc2", "memory grows through its owner: mem_grow(), list_push(), buf_grow()")
#undef safe_erealloc
#define safe_erealloc(...) OWN_FORBID_("safe_erealloc", "memory grows through its owner: mem_grow(), list_push(), buf_grow()")
#undef perealloc
#define perealloc(...) OWN_FORBID_("perealloc", "memory grows through its owner: mem_grow(), list_push(), buf_grow()")
#undef perealloc2
#define perealloc2(...) OWN_FORBID_("perealloc2", "memory grows through its owner: mem_grow(), list_push(), buf_grow()")
#undef safe_perealloc
#define safe_perealloc(...) OWN_FORBID_("safe_perealloc", "memory grows through its owner: mem_grow(), list_push(), buf_grow()")
#undef realloc
#define realloc(...) OWN_FORBID_("realloc", "memory grows through its owner: mem_grow(), list_push(), buf_grow(), libc_list_push()")

#undef smart_str_free
#define smart_str_free(...) OWN_FORBID_("smart_str_free", "built text is freed by its owner (OWN_TEXT), a field of it with text_drop()")
#undef smart_str_free_ex
#define smart_str_free_ex(...) OWN_FORBID_("smart_str_free_ex", "built text is freed by its owner (OWN_TEXT), a field of it with text_drop()")
#undef FREE_HASHTABLE
#define FREE_HASHTABLE(...) OWN_FORBID_("FREE_HASHTABLE", "a table is ended by its owner: table_drop() of a HashTable *, table_end() of one in place")
#undef zend_hash_destroy
#define zend_hash_destroy(...) OWN_FORBID_("zend_hash_destroy", "a table is ended by its owner: table_drop() of a HashTable *, table_end() of one in place")
#undef zend_hash_graceful_destroy
#define zend_hash_graceful_destroy(...) OWN_FORBID_("zend_hash_graceful_destroy", "a table is ended by its owner: table_drop() of a HashTable *, table_end() of one in place")
#undef zend_hash_graceful_reverse_destroy
#define zend_hash_graceful_reverse_destroy(...) OWN_FORBID_("zend_hash_graceful_reverse_destroy", "a table is ended by its owner: table_drop() of a HashTable *, table_end() of one in place")
#undef zend_hash_release
#define zend_hash_release(...) OWN_FORBID_("zend_hash_release", "a table is ended by its owner: table_drop() of a HashTable *, table_end() of one in place")

#undef OBJ_RELEASE
#define OBJ_RELEASE(...) OWN_FORBID_("OBJ_RELEASE", "an object is dropped or shared by its place: obj_drop(), obj_share(), or an OWN_OBJ")
#undef zend_object_release
#define zend_object_release(...) OWN_FORBID_("zend_object_release", "an object is dropped or shared by its place: obj_drop(), obj_share(), or an OWN_OBJ")

#undef zend_array_release
#define zend_array_release(...) OWN_FORBID_("zend_array_release", "an array is dropped by its place: arr_drop(), or an OWN_ARR")
#undef zend_array_destroy
#define zend_array_destroy(...) OWN_FORBID_("zend_array_destroy", "an array is dropped by its place: arr_drop(), or an OWN_ARR")

#undef ZVAL_OBJ
#define ZVAL_OBJ(...) OWN_FORBID_("ZVAL_OBJ", "a value takes an object with val_set_obj(), or counts it with ZVAL_OBJ_COPY()")
#undef RETURN_OBJ
#define RETURN_OBJ(...) OWN_FORBID_("RETURN_OBJ", "a value takes an object with val_set_obj(), or counts it with ZVAL_OBJ_COPY()")
#undef RETVAL_OBJ
#define RETVAL_OBJ(...) OWN_FORBID_("RETVAL_OBJ", "a value takes an object with val_set_obj(), or counts it with ZVAL_OBJ_COPY()")
#undef ZVAL_ARR
#define ZVAL_ARR(...) OWN_FORBID_("ZVAL_ARR", "a value takes an array with val_set_arr(), or shares a value that holds one with val_share()")
#undef RETURN_ARR
#define RETURN_ARR(...) OWN_FORBID_("RETURN_ARR", "a value takes an array with val_set_arr(), or shares a value that holds one with val_share()")
#undef RETVAL_ARR
#define RETVAL_ARR(...) OWN_FORBID_("RETVAL_ARR", "a value takes an array with val_set_arr(), or shares a value that holds one with val_share()")
#undef ZVAL_RES
#define ZVAL_RES(...) OWN_FORBID_("ZVAL_RES", "a pointer put into a value with no count is two owners: val_share(), val_set_str_shared()")
#undef RETURN_RES
#define RETURN_RES(...) OWN_FORBID_("RETURN_RES", "a pointer put into a value with no count is two owners: val_share(), val_set_str_shared()")
#undef RETVAL_RES
#define RETVAL_RES(...) OWN_FORBID_("RETVAL_RES", "a pointer put into a value with no count is two owners: val_share(), val_set_str_shared()")
#undef ZVAL_REF
#define ZVAL_REF(...) OWN_FORBID_("ZVAL_REF", "a pointer put into a value with no count is two owners: val_share(), val_set_str_shared()")
#undef ZVAL_INTERNED_STR
#define ZVAL_INTERNED_STR(...) OWN_FORBID_("ZVAL_INTERNED_STR", "a pointer put into a value with no count is two owners: val_share(), val_set_str_shared()")
#undef RETURN_INTERNED_STR
#define RETURN_INTERNED_STR(...) OWN_FORBID_("RETURN_INTERNED_STR", "a pointer put into a value with no count is two owners: val_share(), val_set_str_shared()")
#undef RETVAL_INTERNED_STR
#define RETVAL_INTERNED_STR(...) OWN_FORBID_("RETVAL_INTERNED_STR", "a pointer put into a value with no count is two owners: val_share(), val_set_str_shared()")

#undef zend_list_close
#define zend_list_close(...) OWN_FORBID_("zend_list_close", "a resource has no owner in own.h yet: it gets one with the first file that needs it")
#undef zend_list_delete
#define zend_list_delete(...) OWN_FORBID_("zend_list_delete", "a resource has no owner in own.h yet: it gets one with the first file that needs it")
#undef zend_list_free
#define zend_list_free(...) OWN_FORBID_("zend_list_free", "a resource has no owner in own.h yet: it gets one with the first file that needs it")

// A new string in an empty place owns what it made: these stay PHP's, and
// RETURN_STRING() and its kin with them.
#undef ZVAL_STRINGL
#define ZVAL_STRINGL(z, bytes, len) own_val_new_bytes_(z, bytes, len)
#undef ZVAL_STRING
#define ZVAL_STRING(z, text) own_val_new_text_(z, text)
#undef ZVAL_STRINGL_FAST
#define ZVAL_STRINGL_FAST(z, bytes, len) own_val_new_bytes_fast_(z, bytes, len)
#undef ZVAL_OBJ_COPY
#define ZVAL_OBJ_COPY(z, object) own_val_new_object_(z, object)
#undef SEPARATE_ARRAY
#define SEPARATE_ARRAY(z) own_separate_array_(z)

#undef ZVAL_EMPTY_STRING
#define ZVAL_EMPTY_STRING(z) own_val_new_empty_string_(z)
#undef ZVAL_CHAR
#define ZVAL_CHAR(z, c) own_val_new_char_(z, c)
#undef ZVAL_EMPTY_ARRAY
#define ZVAL_EMPTY_ARRAY(z) own_val_new_empty_array_(z)
#undef array_init
#define array_init(z) own_array_init_(z)
#undef array_init_size
#define array_init_size(z, size) own_array_init_size_(z, size)
#undef php_stream_to_zval
#define php_stream_to_zval(stream, z) own_stream_to_zval_(stream, z)
#undef zend_release_properties
#define zend_release_properties(props) own_release_properties_(props)

// The bytes of a string of PHP's are borrowed, and read: a string may be
// shared with code that counts on it as it is. Text is built in an OWN_TEXT.
#undef ZSTR_VAL
#define ZSTR_VAL(zstr) ((const char *)(zstr)->val)

// PHP's loops over a table take its first element and its length before the
// first step, and the code that a body runs can free both (own_walk.h). Each
// is a loop that never turns here, so its one error is the one with the word.
#define OWN_FORBID_LOOP_(loop) \
	OWN_FORBID_(loop, "a walk holds what it walks: EACH_VAL() and its kin, or EACH_PTR() for a table that is no value (own_walk.h)"); \
	for (; 0;)
#undef _ZEND_HASH_FOREACH_VAL
#define _ZEND_HASH_FOREACH_VAL(...) OWN_FORBID_LOOP_("_ZEND_HASH_FOREACH_VAL")
#undef ZEND_HASH_FOREACH
#define ZEND_HASH_FOREACH(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH")
#undef ZEND_HASH_FOREACH_BUCKET
#define ZEND_HASH_FOREACH_BUCKET(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_BUCKET")
#undef ZEND_HASH_FOREACH_BUCKET_FROM
#define ZEND_HASH_FOREACH_BUCKET_FROM(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_BUCKET_FROM")
#undef ZEND_HASH_FOREACH_FROM
#define ZEND_HASH_FOREACH_FROM(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_FROM")
#undef ZEND_HASH_FOREACH_KEY
#define ZEND_HASH_FOREACH_KEY(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_KEY")
#undef ZEND_HASH_FOREACH_KEY_PTR
#define ZEND_HASH_FOREACH_KEY_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_KEY_PTR")
#undef ZEND_HASH_FOREACH_KEY_VAL
#define ZEND_HASH_FOREACH_KEY_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_KEY_VAL")
#undef ZEND_HASH_FOREACH_KEY_VAL_IND
#define ZEND_HASH_FOREACH_KEY_VAL_IND(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_KEY_VAL_IND")
#undef ZEND_HASH_FOREACH_NUM_KEY
#define ZEND_HASH_FOREACH_NUM_KEY(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_NUM_KEY")
#undef ZEND_HASH_FOREACH_NUM_KEY_PTR
#define ZEND_HASH_FOREACH_NUM_KEY_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_NUM_KEY_PTR")
#undef ZEND_HASH_FOREACH_NUM_KEY_VAL
#define ZEND_HASH_FOREACH_NUM_KEY_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_NUM_KEY_VAL")
#undef ZEND_HASH_FOREACH_PTR
#define ZEND_HASH_FOREACH_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_PTR")
#undef ZEND_HASH_FOREACH_PTR_FROM
#define ZEND_HASH_FOREACH_PTR_FROM(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_PTR_FROM")
#undef ZEND_HASH_FOREACH_STR_KEY
#define ZEND_HASH_FOREACH_STR_KEY(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_STR_KEY")
#undef ZEND_HASH_FOREACH_STR_KEY_PTR
#define ZEND_HASH_FOREACH_STR_KEY_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_STR_KEY_PTR")
#undef ZEND_HASH_FOREACH_STR_KEY_VAL
#define ZEND_HASH_FOREACH_STR_KEY_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_STR_KEY_VAL")
#undef ZEND_HASH_FOREACH_STR_KEY_VAL_FROM
#define ZEND_HASH_FOREACH_STR_KEY_VAL_FROM(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_STR_KEY_VAL_FROM")
#undef ZEND_HASH_FOREACH_STR_KEY_VAL_IND
#define ZEND_HASH_FOREACH_STR_KEY_VAL_IND(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_STR_KEY_VAL_IND")
#undef ZEND_HASH_FOREACH_VAL
#define ZEND_HASH_FOREACH_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_VAL")
#undef ZEND_HASH_FOREACH_VAL_IND
#define ZEND_HASH_FOREACH_VAL_IND(...) OWN_FORBID_LOOP_("ZEND_HASH_FOREACH_VAL_IND")
#undef ZEND_HASH_MAP_FOREACH
#define ZEND_HASH_MAP_FOREACH(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH")
#undef ZEND_HASH_MAP_FOREACH_BUCKET
#define ZEND_HASH_MAP_FOREACH_BUCKET(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_BUCKET")
#undef ZEND_HASH_MAP_FOREACH_BUCKET_FROM
#define ZEND_HASH_MAP_FOREACH_BUCKET_FROM(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_BUCKET_FROM")
#undef ZEND_HASH_MAP_FOREACH_FROM
#define ZEND_HASH_MAP_FOREACH_FROM(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_FROM")
#undef ZEND_HASH_MAP_FOREACH_KEY
#define ZEND_HASH_MAP_FOREACH_KEY(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_KEY")
#undef ZEND_HASH_MAP_FOREACH_KEY_PTR
#define ZEND_HASH_MAP_FOREACH_KEY_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_KEY_PTR")
#undef ZEND_HASH_MAP_FOREACH_KEY_VAL
#define ZEND_HASH_MAP_FOREACH_KEY_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_KEY_VAL")
#undef ZEND_HASH_MAP_FOREACH_KEY_VAL_IND
#define ZEND_HASH_MAP_FOREACH_KEY_VAL_IND(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_KEY_VAL_IND")
#undef ZEND_HASH_MAP_FOREACH_NUM_KEY
#define ZEND_HASH_MAP_FOREACH_NUM_KEY(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_NUM_KEY")
#undef ZEND_HASH_MAP_FOREACH_NUM_KEY_PTR
#define ZEND_HASH_MAP_FOREACH_NUM_KEY_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_NUM_KEY_PTR")
#undef ZEND_HASH_MAP_FOREACH_NUM_KEY_VAL
#define ZEND_HASH_MAP_FOREACH_NUM_KEY_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_NUM_KEY_VAL")
#undef ZEND_HASH_MAP_FOREACH_PTR
#define ZEND_HASH_MAP_FOREACH_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_PTR")
#undef ZEND_HASH_MAP_FOREACH_PTR_FROM
#define ZEND_HASH_MAP_FOREACH_PTR_FROM(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_PTR_FROM")
#undef ZEND_HASH_MAP_FOREACH_STR_KEY
#define ZEND_HASH_MAP_FOREACH_STR_KEY(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_STR_KEY")
#undef ZEND_HASH_MAP_FOREACH_STR_KEY_PTR
#define ZEND_HASH_MAP_FOREACH_STR_KEY_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_STR_KEY_PTR")
#undef ZEND_HASH_MAP_FOREACH_STR_KEY_VAL
#define ZEND_HASH_MAP_FOREACH_STR_KEY_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_STR_KEY_VAL")
#undef ZEND_HASH_MAP_FOREACH_STR_KEY_VAL_FROM
#define ZEND_HASH_MAP_FOREACH_STR_KEY_VAL_FROM(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_STR_KEY_VAL_FROM")
#undef ZEND_HASH_MAP_FOREACH_STR_KEY_VAL_IND
#define ZEND_HASH_MAP_FOREACH_STR_KEY_VAL_IND(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_STR_KEY_VAL_IND")
#undef ZEND_HASH_MAP_FOREACH_VAL
#define ZEND_HASH_MAP_FOREACH_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_VAL")
#undef ZEND_HASH_MAP_FOREACH_VAL_IND
#define ZEND_HASH_MAP_FOREACH_VAL_IND(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_FOREACH_VAL_IND")
#undef ZEND_HASH_PACKED_FOREACH
#define ZEND_HASH_PACKED_FOREACH(...) OWN_FORBID_LOOP_("ZEND_HASH_PACKED_FOREACH")
#undef ZEND_HASH_PACKED_FOREACH_FROM
#define ZEND_HASH_PACKED_FOREACH_FROM(...) OWN_FORBID_LOOP_("ZEND_HASH_PACKED_FOREACH_FROM")
#undef ZEND_HASH_PACKED_FOREACH_KEY
#define ZEND_HASH_PACKED_FOREACH_KEY(...) OWN_FORBID_LOOP_("ZEND_HASH_PACKED_FOREACH_KEY")
#undef ZEND_HASH_PACKED_FOREACH_KEY_PTR
#define ZEND_HASH_PACKED_FOREACH_KEY_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_PACKED_FOREACH_KEY_PTR")
#undef ZEND_HASH_PACKED_FOREACH_KEY_VAL
#define ZEND_HASH_PACKED_FOREACH_KEY_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_PACKED_FOREACH_KEY_VAL")
#undef ZEND_HASH_PACKED_FOREACH_PTR
#define ZEND_HASH_PACKED_FOREACH_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_PACKED_FOREACH_PTR")
#undef ZEND_HASH_PACKED_FOREACH_VAL
#define ZEND_HASH_PACKED_FOREACH_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_PACKED_FOREACH_VAL")
#undef _ZEND_HASH_REVERSE_FOREACH_VAL
#define _ZEND_HASH_REVERSE_FOREACH_VAL(...) OWN_FORBID_LOOP_("_ZEND_HASH_REVERSE_FOREACH_VAL")
#undef ZEND_HASH_REVERSE_FOREACH
#define ZEND_HASH_REVERSE_FOREACH(...) OWN_FORBID_LOOP_("ZEND_HASH_REVERSE_FOREACH")
#undef ZEND_HASH_REVERSE_FOREACH_BUCKET
#define ZEND_HASH_REVERSE_FOREACH_BUCKET(...) OWN_FORBID_LOOP_("ZEND_HASH_REVERSE_FOREACH_BUCKET")
#undef ZEND_HASH_REVERSE_FOREACH_KEY
#define ZEND_HASH_REVERSE_FOREACH_KEY(...) OWN_FORBID_LOOP_("ZEND_HASH_REVERSE_FOREACH_KEY")
#undef ZEND_HASH_REVERSE_FOREACH_KEY_PTR
#define ZEND_HASH_REVERSE_FOREACH_KEY_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_REVERSE_FOREACH_KEY_PTR")
#undef ZEND_HASH_REVERSE_FOREACH_KEY_VAL
#define ZEND_HASH_REVERSE_FOREACH_KEY_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_REVERSE_FOREACH_KEY_VAL")
#undef ZEND_HASH_REVERSE_FOREACH_KEY_VAL_IND
#define ZEND_HASH_REVERSE_FOREACH_KEY_VAL_IND(...) OWN_FORBID_LOOP_("ZEND_HASH_REVERSE_FOREACH_KEY_VAL_IND")
#undef ZEND_HASH_REVERSE_FOREACH_NUM_KEY
#define ZEND_HASH_REVERSE_FOREACH_NUM_KEY(...) OWN_FORBID_LOOP_("ZEND_HASH_REVERSE_FOREACH_NUM_KEY")
#undef ZEND_HASH_REVERSE_FOREACH_NUM_KEY_PTR
#define ZEND_HASH_REVERSE_FOREACH_NUM_KEY_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_REVERSE_FOREACH_NUM_KEY_PTR")
#undef ZEND_HASH_REVERSE_FOREACH_NUM_KEY_VAL
#define ZEND_HASH_REVERSE_FOREACH_NUM_KEY_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_REVERSE_FOREACH_NUM_KEY_VAL")
#undef ZEND_HASH_REVERSE_FOREACH_PTR
#define ZEND_HASH_REVERSE_FOREACH_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_REVERSE_FOREACH_PTR")
#undef ZEND_HASH_REVERSE_FOREACH_STR_KEY
#define ZEND_HASH_REVERSE_FOREACH_STR_KEY(...) OWN_FORBID_LOOP_("ZEND_HASH_REVERSE_FOREACH_STR_KEY")
#undef ZEND_HASH_REVERSE_FOREACH_STR_KEY_PTR
#define ZEND_HASH_REVERSE_FOREACH_STR_KEY_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_REVERSE_FOREACH_STR_KEY_PTR")
#undef ZEND_HASH_REVERSE_FOREACH_STR_KEY_VAL
#define ZEND_HASH_REVERSE_FOREACH_STR_KEY_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_REVERSE_FOREACH_STR_KEY_VAL")
#undef ZEND_HASH_REVERSE_FOREACH_STR_KEY_VAL_IND
#define ZEND_HASH_REVERSE_FOREACH_STR_KEY_VAL_IND(...) OWN_FORBID_LOOP_("ZEND_HASH_REVERSE_FOREACH_STR_KEY_VAL_IND")
#undef ZEND_HASH_REVERSE_FOREACH_VAL
#define ZEND_HASH_REVERSE_FOREACH_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_REVERSE_FOREACH_VAL")
#undef ZEND_HASH_REVERSE_FOREACH_VAL_IND
#define ZEND_HASH_REVERSE_FOREACH_VAL_IND(...) OWN_FORBID_LOOP_("ZEND_HASH_REVERSE_FOREACH_VAL_IND")
#undef ZEND_HASH_MAP_REVERSE_FOREACH
#define ZEND_HASH_MAP_REVERSE_FOREACH(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_REVERSE_FOREACH")
#undef ZEND_HASH_MAP_REVERSE_FOREACH_BUCKET
#define ZEND_HASH_MAP_REVERSE_FOREACH_BUCKET(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_REVERSE_FOREACH_BUCKET")
#undef ZEND_HASH_MAP_REVERSE_FOREACH_KEY
#define ZEND_HASH_MAP_REVERSE_FOREACH_KEY(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_REVERSE_FOREACH_KEY")
#undef ZEND_HASH_MAP_REVERSE_FOREACH_KEY_PTR
#define ZEND_HASH_MAP_REVERSE_FOREACH_KEY_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_REVERSE_FOREACH_KEY_PTR")
#undef ZEND_HASH_MAP_REVERSE_FOREACH_KEY_VAL
#define ZEND_HASH_MAP_REVERSE_FOREACH_KEY_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_REVERSE_FOREACH_KEY_VAL")
#undef ZEND_HASH_MAP_REVERSE_FOREACH_KEY_VAL_IND
#define ZEND_HASH_MAP_REVERSE_FOREACH_KEY_VAL_IND(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_REVERSE_FOREACH_KEY_VAL_IND")
#undef ZEND_HASH_MAP_REVERSE_FOREACH_NUM_KEY
#define ZEND_HASH_MAP_REVERSE_FOREACH_NUM_KEY(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_REVERSE_FOREACH_NUM_KEY")
#undef ZEND_HASH_MAP_REVERSE_FOREACH_NUM_KEY_PTR
#define ZEND_HASH_MAP_REVERSE_FOREACH_NUM_KEY_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_REVERSE_FOREACH_NUM_KEY_PTR")
#undef ZEND_HASH_MAP_REVERSE_FOREACH_NUM_KEY_VAL
#define ZEND_HASH_MAP_REVERSE_FOREACH_NUM_KEY_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_REVERSE_FOREACH_NUM_KEY_VAL")
#undef ZEND_HASH_MAP_REVERSE_FOREACH_PTR
#define ZEND_HASH_MAP_REVERSE_FOREACH_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_REVERSE_FOREACH_PTR")
#undef ZEND_HASH_MAP_REVERSE_FOREACH_STR_KEY
#define ZEND_HASH_MAP_REVERSE_FOREACH_STR_KEY(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_REVERSE_FOREACH_STR_KEY")
#undef ZEND_HASH_MAP_REVERSE_FOREACH_STR_KEY_PTR
#define ZEND_HASH_MAP_REVERSE_FOREACH_STR_KEY_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_REVERSE_FOREACH_STR_KEY_PTR")
#undef ZEND_HASH_MAP_REVERSE_FOREACH_STR_KEY_VAL
#define ZEND_HASH_MAP_REVERSE_FOREACH_STR_KEY_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_REVERSE_FOREACH_STR_KEY_VAL")
#undef ZEND_HASH_MAP_REVERSE_FOREACH_STR_KEY_VAL_IND
#define ZEND_HASH_MAP_REVERSE_FOREACH_STR_KEY_VAL_IND(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_REVERSE_FOREACH_STR_KEY_VAL_IND")
#undef ZEND_HASH_MAP_REVERSE_FOREACH_VAL
#define ZEND_HASH_MAP_REVERSE_FOREACH_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_REVERSE_FOREACH_VAL")
#undef ZEND_HASH_MAP_REVERSE_FOREACH_VAL_IND
#define ZEND_HASH_MAP_REVERSE_FOREACH_VAL_IND(...) OWN_FORBID_LOOP_("ZEND_HASH_MAP_REVERSE_FOREACH_VAL_IND")
#undef ZEND_HASH_PACKED_REVERSE_FOREACH
#define ZEND_HASH_PACKED_REVERSE_FOREACH(...) OWN_FORBID_LOOP_("ZEND_HASH_PACKED_REVERSE_FOREACH")
#undef ZEND_HASH_PACKED_REVERSE_FOREACH_KEY
#define ZEND_HASH_PACKED_REVERSE_FOREACH_KEY(...) OWN_FORBID_LOOP_("ZEND_HASH_PACKED_REVERSE_FOREACH_KEY")
#undef ZEND_HASH_PACKED_REVERSE_FOREACH_KEY_PTR
#define ZEND_HASH_PACKED_REVERSE_FOREACH_KEY_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_PACKED_REVERSE_FOREACH_KEY_PTR")
#undef ZEND_HASH_PACKED_REVERSE_FOREACH_KEY_VAL
#define ZEND_HASH_PACKED_REVERSE_FOREACH_KEY_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_PACKED_REVERSE_FOREACH_KEY_VAL")
#undef ZEND_HASH_PACKED_REVERSE_FOREACH_PTR
#define ZEND_HASH_PACKED_REVERSE_FOREACH_PTR(...) OWN_FORBID_LOOP_("ZEND_HASH_PACKED_REVERSE_FOREACH_PTR")
#undef ZEND_HASH_PACKED_REVERSE_FOREACH_VAL
#define ZEND_HASH_PACKED_REVERSE_FOREACH_VAL(...) OWN_FORBID_LOOP_("ZEND_HASH_PACKED_REVERSE_FOREACH_VAL")
// The end of such a loop said nothing of its own.
#undef ZEND_HASH_FOREACH_END
#define ZEND_HASH_FOREACH_END(...) (void)0
#undef ZEND_HASH_FOREACH_END_DEL
#define ZEND_HASH_FOREACH_END_DEL(...) (void)0
#undef ZEND_HASH_MAP_FOREACH_END_DEL
#define ZEND_HASH_MAP_FOREACH_END_DEL(...) (void)0

// From here on, in the file's own code: a pointer loses its const by no
// conversion and no cast (a borrowed pointer is const, so nothing is written
// through one), a pointer to one type is not taken for a pointer to another
// (an element of one size in a slot of another's), an owner's inside is not returned, and the two arguments of
// a span are not taken apart.
#if defined(__clang__)
#pragma clang diagnostic error "-Wincompatible-pointer-types-discards-qualifiers"
#pragma clang diagnostic error "-Wincompatible-pointer-types"
#pragma clang diagnostic error "-Wcast-qual"
#pragma clang diagnostic error "-Wreturn-stack-address"
#pragma clang diagnostic error "-Wint-conversion"
#pragma clang diagnostic error "-Wunused-result"
#pragma clang diagnostic error "-Wunused-value"
#else
#pragma GCC diagnostic error "-Wdiscarded-qualifiers"
#pragma GCC diagnostic error "-Wincompatible-pointer-types"
#pragma GCC diagnostic error "-Wcast-qual"
#pragma GCC diagnostic error "-Wreturn-local-addr"
#pragma GCC diagnostic error "-Wint-conversion"
#pragma GCC diagnostic error "-Wunused-result"
#pragma GCC diagnostic error "-Wunused-value"
#endif

// An owner's type and inside are the layer's: its value is reached through
// val_of(), str_of(), mem_at() and their kin, and what the words are made of
// is not called by hand.
#pragma GCC poison own_val own_str own_obj own_arr own_text
#pragma GCC poison own_z_ own_s_ own_slot_ own_o_ own_a_ own_p_ own_c_ own_n_ own_cap_ own_t_ own_v_ own_no_copy_
#pragma GCC poison own_val_end_ own_val_place_ own_zval_place_ own_val_drop_ own_val_move_ own_val_share_ own_val_swap_ own_val_unshare_ own_fault_last_count_ own_val_out_
#pragma GCC poison own_str_end_ own_str_place_ own_slot_place_ own_strp_place_ own_str_put_ own_str_out_ own_slot_out_ own_str_filled_
#pragma GCC poison own_str_copy_ own_str_move_ own_str_give_ own_val_set_str_ own_val_set_str_shared_
#pragma GCC poison own_arr_put_ own_arr_put_shared_ own_arr_put_shared_under_ own_arr_put_name_ own_arr_put_str_ own_arr_push_
#pragma GCC poison own_obj_put_ own_obj_end_ own_obj_place_ own_objp_place_ own_obj_counted_ own_obj_move_ own_val_set_obj_
#pragma GCC poison own_arr_set_ own_arr_end_ own_arr_place_ own_arrp_place_ own_val_set_arr_
#pragma GCC poison own_table_drop_ own_table_new_ own_table_end_
#pragma GCC poison own_val_new_bytes_ own_val_new_text_ own_val_new_bytes_fast_ own_val_new_object_ own_val_new_empty_string_
#pragma GCC poison own_val_new_char_ own_val_new_empty_array_ own_separate_array_ own_array_init_ own_array_init_size_ own_stream_to_zval_ own_release_properties_ own_input_filter_
#pragma GCC poison own_fault_past_ own_never_past_ own_index_ own_index32_ own_index_signed_ own_range_ own_mem_end_ own_mem_alloc_ own_mem_again_ own_mem_write_
#pragma GCC poison own_mem_free_ own_mem_free_persistent_ own_libc_end_ own_list_more_ own_list_twice_ own_list_last_
#pragma GCC poison own_libc_zeroed_ own_libc_free_ own_libc_again_ own_libc_list_room_ own_c1_ own_cm_ own_cl_ own_ct_ own_libc_tailed_
#pragma GCC poison own_buf_grow_ own_buf_write_ own_buf_move_ own_text_end_ own_text_bytes_ own_text_len_ own_text_int_len_ own_text_piece_ own_text_drop_ own_text_move_ own_text_overwrite_ own_call_ own_call_known_ own_call_arg_
#pragma GCC poison own_walk own_w_ own_wa_ own_wz_ own_wc_ own_wi_ own_ws_ own_walk_held_ own_walk_end_ own_walk_on_ own_walk_empty_
#pragma GCC poison own_walk_key_ own_walk_str_key_ own_table_walk own_ta_ own_ti_ own_tn_ own_tz_ own_walk_table_ own_walk_table_next_ own_walk_table_num_ own_walk_table_key_ own_walk_no_property_
// A copy of an owner needs its type, which has no name here: the words that
// would take it from a variable are gone too.
#pragma GCC poison typeof __typeof__ __typeof typeof_unqual __typeof_unqual__ __auto_type auto

#endif
