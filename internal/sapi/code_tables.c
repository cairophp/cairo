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
// have the statics that the thread gave them, but for the caches of the app's
// functions: a cache remembers what a name stood for, and what a script
// declared is gone with the script.
//
// Cairo's functions keep one cache for all, because calls of theirs are under
// way as a script begins and as it ends. PHP makes a function's cache as the
// caller looks the function up, and a caller that remembers one from its last
// call takes it for made. So every function has its cache before a script can
// run, and a set has one for each. What Cairo's functions remember of a
// script's own classes goes with those (forget_classes()).
#include <php.h>
#include <zend_constants.h>
#include <zend_map_ptr.h>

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

// The functions that the thread has with a cache: Cairo's and the app's.
REQUEST_LIST(zend_op_array *, cairos);
REQUEST_LIST(zend_op_array *, apps);
static __thread size_t apps_size;     // of the app's caches together
static __thread uint32_t apps_direct;  // how many of them are not in the map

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

// The function's cache, and those of the closures that are written in it.
static void prepare_cache(zend_op_array *code)
{
	zend_init_func_run_time_cache(code);
	if (cairo_is_own_file(code->filename)) {
		list_push(&cairos, code);
	} else if (code->cache_size > 0) {
		list_push(&apps, code);
		apps_size += code->cache_size;
		apps_direct += !ZEND_MAP_PTR_IS_OFFSET(code->run_time_cache);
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

static void prepare(void)
{
	list_cut(&cairos, 0);
	list_cut(&apps, 0);
	apps_size = 0;
	apps_direct = 0;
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
		EACH_PTR(&ce->function_table, code) {
			prepare_function(code);
		}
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

// Empty caches for the app's functions. The set has the thread's map by now.
static bool new_caches(cairo_code_tables *t)
{
	if (!libc_mem_new(t->caches, apps_size) || !libc_mem_new(t->direct, apps_direct)) {
		return false;
	}
	size_t at = 0;
	uint32_t direct = 0;
	for (uint32_t i = 0; i < list_count(&apps); i++) {
		zend_op_array *code = list_at(&apps, i);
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

bool cairo_code_tables_begin(cairo_code_tables *t)
{
	if (t->functions == NULL || t->from_functions != EG(function_table)->nNumUsed || t->from_classes != EG(class_table)->nNumUsed
		|| t->from_constants != EG(zend_constants)->nNumUsed) {
		copy_tables(t);
	}
	copy_map(t);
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
			zend_op_array *code;
			EACH_PTR(&ce->function_table, code) {
				if (code->type == ZEND_USER_FUNCTION && code->scope == ce) {
					drop_statics(code);
				}
			}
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

// Whether a class that opcache does not have, and which so goes with the
// script, still has objects. What only the collector could free is no reason.
// *any: there are such classes.
static bool classes_live(uint32_t own, bool *any)
{
	uint32_t going = 0;
	HashTable gone;
	zend_hash_init(&gone, 8, NULL, NULL, 0);
	for (uint32_t i = own; i < EG(class_table)->nNumUsed; i++) {
		const zend_class_entry *ce = at(EG(class_table), i);
		if (ce != NULL && ce->type == ZEND_USER_CLASS && (ce->ce_flags & ZEND_ACC_IMMUTABLE) == 0) {
			zend_hash_index_add_empty_element(&gone, (zend_ulong)(uintptr_t)ce);
			going++;
		}
	}
	bool found = false;
	if (going > 0) {
		zend_gc_collect_cycles();
		for (uint32_t i = 1; i < EG(objects_store).top && !found; i++) {
			const zend_object *object = EG(objects_store).object_buckets[i];
			found = IS_OBJ_VALID(object) && zend_hash_index_exists(&gone, (zend_ulong)(uintptr_t)object->ce);
		}
	}
	table_end(&gone);
	*any = going > 0;
	return found;
}

// What Cairo's functions remember of classes, by their address, that are gone:
// the next class there can be another. PHP looks up again what a cache lacks.
static void forget_classes(void)
{
	for (uint32_t i = 0; i < list_count(&cairos); i++) {
		const zend_op_array *code = list_at(&cairos, i);
		memset(ZEND_MAP_PTR_GET(code->run_time_cache), 0, code->cache_size);
	}
}

bool cairo_code_tables_cut(const cairo_code_tables *t, bool *forgot)
{
	bool own;
	*forgot = false;
	cut(EG(zend_constants), t->own_constants);
	if (classes_live(t->own_classes, &own)) {
		return false;
	}
	for (uint32_t i = EG(class_table)->nNumUsed; i-- > t->own_classes;) {
		zend_class_entry *ce = at(EG(class_table), i);
		if (ce != NULL && ce->type == ZEND_USER_CLASS && ZEND_MAP_PTR(ce->mutable_data) && ZEND_MAP_PTR_GET_IMM(ce->mutable_data)) {
			zend_cleanup_mutable_class_data(ce);
		}
	}
	cut(EG(function_table), t->own_functions);
	cut(EG(class_table), t->own_classes);
	if (own) {
		forget_classes();
		*forgot = true;
	}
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
		list_drop(&cairos);
		list_drop(&apps);
	}
}
