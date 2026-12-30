// See code_tables.h.
//
// PHP keeps the code of a request in three tables, in which what was there
// before the request comes first, and at the request's end it cuts them back
// to that (shutdown_executor()). A set here is a copy of the thread's tables
// that a script adds to and that is cut back the same way, in the same order:
// first what the code holds, while everything is still there for the
// destructors, and then the code.
//
// The map of pointers is an array of the thread's in which each function and
// class has places by number, because opcache's code is one for all threads
// and cannot hold what is a thread's: a function's statics and its cache, a
// class's statics. The copy has the thread's own entries, so Cairo's classes
// have the statics that the thread gave them, but not the caches of the
// functions: a cache remembers what a name stood for and which function a
// call went to, and what a script declared is gone with the script. PHP makes
// a function's cache as the caller looks the function up, and a caller that
// remembers one from its last call takes it for made: a function of Cairo's
// that remembered one of the script before would call it with no cache at
// all. So a set has an empty cache for every function of the thread.
//
// A call of Cairo's that is under way as the script begins goes on with the
// thread's cache. It calls Cairo's own functions, which are there before the
// first script (Scripts::run() loads all of them) and have their caches in
// every set; what it remembers of a script's classes goes with those
// (cairo_code_tables_forget_classes()).
#include <php.h>
#include <zend_constants.h>
#include <zend_fibers.h>
#include <zend_map_ptr.h>

#include "code_registered.h"
#include "code_tables.h"
#include "extension.h"
#include "own.h"

#if PHP_VERSION_ID < 80400
#define STATIC_MAP 0
#else
#define STATIC_MAP zend_map_ptr_static_size
#endif

#define ROOM 512   // names that a script can add before a table grows

#define EXCHANGE(type, a, b) do { type was = (a); (a) = (b); (b) = was; } while (0)

// The functions that the thread has with a cache, for which a set has caches
// of its own, and those of them that are Cairo's.
REQUEST_LIST(zend_op_array *, threads);
REQUEST_LIST(zend_op_array *, cairos);
static __thread size_t caches_size;     // of the threads' caches together
static __thread uint32_t caches_direct;  // how many of them are not in the map
// What the fibers begin with, which serves one request after the other.
static __thread const zend_op *serving;

static void exchange_map(cairo_code_tables *t)
{
	EXCHANGE(void *, CG(map_ptr_real_base), t->map_real);
	EXCHANGE(void *, CG(map_ptr_base), t->map_base);
	EXCHANGE(size_t, CG(map_ptr_size), t->map_size);
	EXCHANGE(size_t, CG(map_ptr_last), t->map_last);
}

void cairo_code_tables_exchange(cairo_code_tables *t)
{
	EXCHANGE(HashTable *, EG(function_table), t->functions);
	EXCHANGE(HashTable *, EG(class_table), t->classes);
	EXCHANGE(HashTable *, EG(zend_constants), t->constants);
	EXCHANGE(HashTable, CG(interned_strings), t->strings);
	CG(function_table) = EG(function_table);
	CG(class_table) = EG(class_table);
	exchange_map(t);
	for (size_t i = 0; i < libc_mem_count(t->direct); i++) {
		cairo_code_cache *one = &libc_mem_at(t->direct, i);
		void *was = ZEND_MAP_PTR(one->code->run_time_cache);
		ZEND_MAP_PTR_INIT(one->code->run_time_cache, one->cache);
		one->cache = was;
	}
}

// ---- the copy ----------------------------------------------------------------

// Where a function's statics are: in the map, or in the function itself where
// opcache does not have it. NULL for one with none.
static zend_array **statics_of(zend_op_array *code)
{
	if (code->static_variables == NULL || !ZEND_MAP_PTR(code->static_variables_ptr)) {
		return NULL;
	}
	return ZEND_MAP_PTR_IS_OFFSET(code->static_variables_ptr)
		? (zend_array **)ZEND_MAP_PTR_OFFSET2PTR((uintptr_t)ZEND_MAP_PTR(code->static_variables_ptr))
		: (zend_array **)&ZEND_MAP_PTR(code->static_variables_ptr);
}

bool cairo_is_own_file(const zend_string *file)
{
	const char *dir = cairo_runtime_files_dir();
	size_t len = strlen(dir);
	return file != NULL && ZSTR_LEN(file) > len && ZSTR_VAL(file)[len] == '/' && memcmp(ZSTR_VAL(file), dir, len) == 0;
}

// The function that the running fiber began with.
static const zend_op *first_of_fiber(void)
{
	const zend_execute_data *frame = EG(current_execute_data);
	const zend_op *first = NULL;
	for (; EG(active_fiber) != NULL && frame != NULL && frame != EG(active_fiber)->stack_bottom; frame = frame->prev_execute_data) {
		first = frame->func != NULL && ZEND_USER_CODE(frame->func->type) ? frame->func->op_array.opcodes : first;
	}
	return first;
}

// The function's cache, and those of the closures that are written in it.
static void prepare_cache(zend_op_array *code)
{
	zend_init_func_run_time_cache(code);
	if (code->cache_size > 0) {
		if (cairo_is_own_file(code->filename)) {
			list_push(&cairos, code);
		}
		// A call goes on with the cache it began with, and this one goes on
		// after the script: it has the thread's in every set.
		if (code->opcodes != serving) {
			list_push(&threads, code);
			caches_size += code->cache_size;
			caches_direct += !ZEND_MAP_PTR_IS_OFFSET(code->run_time_cache);
		}
	}
	for (uint32_t i = 0; i < code->num_dynamic_func_defs; i++) {
		prepare_cache(code->dynamic_func_defs[i]);
	}
}

// Every value of a function or a class that is made on its first use is made
// now, in the thread's map: made in a request's it would be gone with it.
static void prepare_function(zend_op_array *code)
{
	if (code->type != ZEND_USER_FUNCTION) {
		return;
	}
	prepare_cache(code);
	zend_array **statics = statics_of(code);
	if (statics != NULL && *statics == NULL) {
		arr_copy(statics, code->static_variables);
	}
}

// Calls a function for each function that is written in the class: its
// methods, and the hooks of its properties.
static void each_function(zend_class_entry *ce, void (*with)(zend_op_array *))
{
	zend_op_array *code;
	EACH_PTR(&ce->function_table, code) {
		if (code->type == ZEND_USER_FUNCTION && code->scope == ce) {
			with(code);
		}
	}
#if PHP_VERSION_ID >= 80400
	zend_property_info *property;
	if (ce->num_hooked_props == 0) {
		return;
	}
	EACH_PTR(&ce->properties_info, property) {
		for (uint32_t i = 0; property->ce == ce && property->hooks != NULL && i < ZEND_PROPERTY_HOOK_COUNT; i++) {
			if (property->hooks[i] != NULL) {
				with(&property->hooks[i]->op_array);
			}
		}
	}
#endif
}

static void prepare(void)
{
	list_cut(&threads, 0);
	list_cut(&cairos, 0);
	caches_size = 0;
	caches_direct = 0;
	serving = first_of_fiber();
	zend_op_array *code;
	EACH_PTR(EG(function_table), code) {
		prepare_function(code);
	}
	zend_class_entry *ce;
	EACH_PTR(EG(class_table), ce) {
		if (ce->type != ZEND_USER_CLASS) {
			continue;
		}
		if (ce->default_static_members_count > 0 && ZEND_MAP_PTR_GET(ce->static_members_table) == NULL) {
			zend_class_init_statics(ce);
		}
		each_function(ce, prepare_function);   // an inherited one is its class's, with its statics
	}
}

static uint32_t copy_table(HashTable **to, const HashTable *from)
{
	table_new(to, from->nNumOfElements + ROOM, from->pDestructor);
	zend_hash_real_init_mixed(*to);
	zend_hash_copy(*to, from, NULL);   // the pointers: the thread's table owns what they lead to
	return (*to)->nNumUsed;
}

// The copy goes and what it leads to stays, which is the thread's.
static void forget_table(HashTable **table)
{
	if (*table != NULL) {
		(*table)->pDestructor = NULL;
		table_drop(table);
	}
}

static void copy_tables(cairo_code_tables *t)
{
	prepare();
	forget_table(&t->functions);
	forget_table(&t->classes);
	forget_table(&t->constants);
	t->own_functions = copy_table(&t->functions, EG(function_table));
	t->own_classes = copy_table(&t->classes, EG(class_table));
	t->own_constants = copy_table(&t->constants, EG(zend_constants));
	t->from_functions = EG(function_table)->nNumUsed;
	t->from_classes = EG(class_table)->nNumUsed;
	t->from_constants = EG(zend_constants)->nNumUsed;
}

static void copy_map(cairo_code_tables *t)
{
	size_t last = CG(map_ptr_last);
	const void *from = CG(map_ptr_real_base);
	exchange_map(t);
	zend_map_ptr_extend(last);   // PHP makes it, and makes it larger, in the memory it has the thread's in
	exchange_map(t);
	memcpy(t->map_real, from, (STATIC_MAP + last) * sizeof(void *));
	t->map_last = last;
}

// Empty caches for the thread's functions. The set has the thread's map by now.
static bool new_caches(cairo_code_tables *t)
{
	if (!libc_mem_new(t->caches, caches_size) || !libc_mem_new(t->direct, caches_direct)) {
		return false;
	}
	size_t at = 0;
	uint32_t direct = 0;
	for (uint32_t i = 0; i < list_count(&threads); i++) {
		zend_op_array *code = list_at(&threads, i);
		void *cache = &libc_mem_at(t->caches, at);
		if (ZEND_MAP_PTR_IS_OFFSET(code->run_time_cache)) {
			*(void **)((char *)t->map_base + (uintptr_t)ZEND_MAP_PTR(code->run_time_cache)) = cache;
		} else {
			libc_mem_at(t->direct, direct++) = (cairo_code_cache){.code = code, .cache = cache};
		}
		at += code->cache_size;
	}
	return true;
}

// PHP finds a literal it has again, and gives the name of a type in it a place
// in the map: the number is one of the map of whoever compiled it first. So
// each set has its literals, as it has its map.
static void new_strings(cairo_code_tables *t)
{
	EXCHANGE(HashTable, CG(interned_strings), t->strings);
	zend_interned_strings_activate();
	EXCHANGE(HashTable, CG(interned_strings), t->strings);
}

void cairo_code_tables_forget_strings(cairo_code_tables *t)
{
	if (zend_hash_num_elements(&t->strings) > 0) {
		cairo_code_registered_forget_strings();
	}
	table_end(&t->strings);
}

bool cairo_code_tables_begin(cairo_code_tables *t)
{
	if (t->functions == NULL || t->from_functions != EG(function_table)->nNumUsed || t->from_classes != EG(class_table)->nNumUsed
		|| t->from_constants != EG(zend_constants)->nNumUsed) {
		copy_tables(t);
	}
	copy_map(t);
	new_strings(t);
	return new_caches(t);
}

// ---- the end -----------------------------------------------------------------

static void drop_statics(zend_op_array *code)
{
	zend_array **statics = code->type == ZEND_USER_FUNCTION ? statics_of(code) : NULL;
	if (statics != NULL) {
		arr_drop(statics);
	}
}

// The element in a place of the table, or NULL.
static void *at(const HashTable *table, uint32_t i)
{
	const zval *place = &table->arData[i].val;
	return i < table->nNumUsed && Z_TYPE_P(place) != IS_UNDEF ? Z_PTR_P(place) : NULL;
}

void cairo_code_tables_drop_values(const cairo_code_tables *t)
{
	for (uint32_t i = EG(function_table)->nNumUsed; i-- > t->own_functions;) {
		zend_op_array *code = at(EG(function_table), i);
		if (code != NULL) {
			drop_statics(code);
		}
	}
	for (uint32_t i = EG(class_table)->nNumUsed; i-- > t->own_classes;) {
		zend_class_entry *ce = at(EG(class_table), i);
		if (ce == NULL || ce->type != ZEND_USER_CLASS) {
			continue;
		}
		if (ce->default_static_members_count > 0) {
			zend_cleanup_internal_class_data(ce);
		}
		if ((ce->ce_flags & ZEND_HAS_STATIC_IN_METHODS) != 0) {
			each_function(ce, drop_statics);
		}
	}
}

static void cut(HashTable *table, uint32_t keep)
{
	while (table->nNumUsed > keep) {
		Bucket *last = &table->arData[table->nNumUsed - 1];
		if (Z_TYPE(last->val) == IS_UNDEF) {
			table->nNumUsed--;
		} else {
			zend_hash_del_bucket(table, last);
		}
	}
}

// Whether the class is one that opcache does not have, and which so goes with
// the script.
static bool goes(const zend_class_entry *ce)
{
	return ce != NULL && ce->type == ZEND_USER_CLASS && (ce->ce_flags & ZEND_ACC_IMMUTABLE) == 0;
}

// The objects in a class's constants and defaults, an enum's cases among them:
// what opcache has of the class is not touched, only what was made of it here.
static void drop_constants(zend_class_entry *ce)
{
	if (ZEND_MAP_PTR(ce->mutable_data)) {
		if (ZEND_MAP_PTR_GET_IMM(ce->mutable_data)) {
			zend_cleanup_mutable_class_data(ce);
		}
		return;
	}
	if (!goes(ce)) {
		return;
	}
	zend_class_constant *constant;
	EACH_PTR(&ce->constants_table, constant) {
		if (constant->ce == ce || (Z_CONSTANT_FLAGS(constant->value) & CONST_OWNED) != 0) {
			val_drop(&constant->value);
		}
	}
	for (int i = 0; ce->default_properties_table != NULL && i < ce->default_properties_count; i++) {
		val_drop(&ce->default_properties_table[i]);
	}
}

// Whether a class that goes with the script still has objects. What only the
// collector could free is no reason, and neither is what the classes hold
// themselves. *any: there are such classes.
static bool classes_live(uint32_t own, bool *any)
{
	HashTable gone;
	zend_hash_init(&gone, 8, NULL, NULL, 0);
	for (uint32_t i = own; i < EG(class_table)->nNumUsed; i++) {
		const zend_class_entry *ce = at(EG(class_table), i);
		if (goes(ce)) {
			zend_hash_index_add_empty_element(&gone, (zend_ulong)(uintptr_t)ce);
		}
	}
	*any = zend_hash_num_elements(&gone) > 0;
	if (*any) {
		zend_gc_collect_cycles();   // its destructors read constants
	}
	for (uint32_t i = own; i < EG(class_table)->nNumUsed; i++) {
		zend_class_entry *ce = at(EG(class_table), i);
		if (ce != NULL && ce->type == ZEND_USER_CLASS) {
			drop_constants(ce);
		}
	}
	bool found = false;
	for (uint32_t i = 1; *any && i < EG(objects_store).top && !found; i++) {
		const zend_object *object = EG(objects_store).object_buckets[i];
		found = IS_OBJ_VALID(object) && zend_hash_index_exists(&gone, (zend_ulong)(uintptr_t)object->ce);
	}
	table_end(&gone);
	return found;
}

void cairo_code_tables_forget_classes(void)
{
	for (uint32_t i = 0; i < list_count(&cairos); i++) {
		const zend_op_array *code = list_at(&cairos, i);
		memset(ZEND_MAP_PTR_GET(code->run_time_cache), 0, code->cache_size);
	}
}

bool cairo_code_tables_cut(const cairo_code_tables *t, bool *gone)
{
	bool own;
	*gone = false;
	cut(EG(zend_constants), t->own_constants);
	if (classes_live(t->own_classes, &own)) {
		return false;
	}
	cut(EG(function_table), t->own_functions);
	cut(EG(class_table), t->own_classes);
	*gone = own;
	return true;
}

void cairo_code_tables_end(cairo_code_tables *t)
{
	if (!CG(unclean_shutdown)) {   // or PHP drops the request's memory as it is
		forget_table(&t->functions);
		forget_table(&t->classes);
		forget_table(&t->constants);
	}
	mem_drop_persistent(t->map_real);
	libc_mem_drop(t->caches);
	libc_mem_drop(t->direct);
}

void cairo_code_tables_shutdown(void)
{
	if (!CG(unclean_shutdown)) {
		list_drop(&threads);
		list_drop(&cairos);
	}
}
