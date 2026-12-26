// One connection behind several objects.
//
// A gate for each connection (nonblock_each.c) knows a connection as the
// object a call is made on. Some libraries put one connection behind
// several: a statement and its result, a channel and its queue, an sftp
// resource, the objects made with one persistent id, the clients of one
// URI. Two fibers on two such objects would be inside one connection at
// once. So the thread remembers which connection, its root, a thing
// belongs to, and a call on any of them enters the same gate.
//
// It needs to know little of an extension:
//  - What a call on a connection returns (an object of the extension, a
//    resource) belongs to that connection.
//  - An object constructed from another object of the extension (a channel
//    from a connection, a queue from a channel) belongs to its connection.
//  - The objects of the classes in nb_named are one connection when they
//    were made with the same name.
// A thing that these rules tie wrongly takes turns with a connection that
// is not its own: slower, never wrong. What they miss is a library that
// shares a connection in a way no call shows.

#include <php.h>

#include "nonblock_roots.h"
#include "own.h"

typedef struct {
	const void *root;
	uint32_t handle;   // of the thing: a resource's is never given twice in a request
	bool resource;
} nb_root;

// Both are the request's memory.
REQUEST_PTR(HashTable *, roots);      // the address of a thing => its nb_root
REQUEST_PTR(HashTable *, names);      // "class:name", a string that the table holds and whose address is the root
REQUEST_PTR(uint32_t, sweep_at);      // how many roots the next sweep waits for
REQUEST_FLAG(closed);                 // the request shuts down: nothing is remembered from here on

#define NB_HOPS 8      // a root can come to belong to another connection later: that far up
#define NB_NAMES 256   // the names a thread keeps; past them every name is one connection
static const char overflow;

// Classes whose objects are one connection when they were made with the
// same name: the first argument of the constructor.
static const struct {
	const char *cls;
	bool unnamed;      // made with no name, they are one connection too
	const char *own;   // an option of the third argument that gives the object a connection of its own
} nb_named[] = {
	{"Memcached", false, NULL},   // its persistent id
	// Its URI: the driver keeps one client for each.
	{"MongoDB\\Driver\\Manager", true, "disableClientPersistence"},
};

static void root_free(zval *v)
{
	nb_root *r = Z_PTR_P(v);
	mem_drop(r);
}

static zend_ulong at(const void *thing)
{
	return (zend_ulong)(uintptr_t)thing;
}

// Whether thing is still what r was written for. It is not read: a
// resource, and an object whose class has PHP's own free handler, go
// without a word, and their memory with them.
static bool alive(const void *thing, const nb_root *r)
{
	if (r->resource) {
		return zend_hash_index_find_ptr(&EG(regular_list), r->handle) == thing;
	}
	return r->handle < EG(objects_store).top && EG(objects_store).object_buckets[r->handle] == thing;
}

// Drops the roots of what is gone, so that the table stays as large as
// what lives.
static void sweep(void)
{
	zend_ulong key;
	const nb_root *r;
	EACH_NUM_PTR(roots, key, r) {
		if (!alive((const void *)(uintptr_t)key, r)) {
			zend_hash_index_del(roots, key);
		}
	}
	sweep_at = zend_hash_num_elements(roots) * 2 + 1024;
}

const void *nb_root_of(const void *thing)
{
	for (int hop = 0; roots != NULL && thing != NULL && hop < NB_HOPS; hop++) {
		const nb_root *r = zend_hash_index_find_ptr(roots, at(thing));
		if (r == NULL) {
			break;
		}
		if (!alive(thing, r)) {
			zend_hash_index_del(roots, at(thing));   // another thing at its address
			break;
		}
		thing = r->root;
	}
	return thing;
}

void nb_root_forget(const void *thing)
{
	if (roots != NULL) {
		zend_hash_index_del(roots, at(thing));
	}
}

static void set(const void *thing, bool resource, const void *root)
{
	if (closed || thing == root) {
		return;
	}
	if (roots == NULL) {
		table_new(&roots, 64, root_free);
		sweep_at = 1024;
	}
	OWN_MEM(nb_root, made);
	mem_new(made, 1);
	mem_at(made, 0).root = root;
	mem_at(made, 0).resource = resource;
	mem_at(made, 0).handle = resource ? (uint32_t)((const zend_resource *)thing)->handle : ((const zend_object *)thing)->handle;
	zend_hash_index_update_ptr(roots, at(thing), mem_give(made));
	if (zend_hash_num_elements(roots) >= sweep_at) {
		sweep();
	}
}

// The root that a name of class ce stands for.
static const void *named(const zend_class_entry *ce, const char *name, size_t len)
{
	if (closed) {
		return &overflow;
	}
	if (names == NULL) {
		table_new(&names, 8, NULL);
	}
	OWN_STR(key);
	str_new(&key, zend_string_concat3, ZSTR_VAL(ce->name), ZSTR_LEN(ce->name), ":", 1, name, len);
	// The table holds the string as the element's key, so the element only
	// points to it.
	const void *known = zend_hash_find_ptr(names, str_of(&key));
	if (known == NULL && zend_hash_num_elements(names) < NB_NAMES) {
		known = zend_hash_add_new_ptr(names, str_of(&key), str_of(&key));
	}
	return known != NULL ? known : (const void *)&overflow;
}

// Whether the constructor was told to share no connection.
static bool made_own(const zend_execute_data *ex, const char *option)
{
	if (option == NULL || ZEND_CALL_NUM_ARGS(ex) < 3) {
		return false;
	}
	const zval *options = call_arg(ex, 3);
	ZVAL_DEREF(options);
	const zval *own = Z_TYPE_P(options) == IS_ARRAY ? zend_hash_str_find(Z_ARRVAL_P(options), option, strlen(option)) : NULL;
	return own != NULL && zend_is_true(own);
}

// Whether obj is of a class of extension m, or of a class that extends one.
static bool of_module(const zend_object *obj, const zend_module_entry *m)
{
	const zend_class_entry *ce = obj->ce;
	while (ce != NULL && ce->type != ZEND_INTERNAL_CLASS) {
		ce = ce->parent;
	}
	return ce != NULL && ce->info.internal.module == m;
}

// The root that the name of a new object of a class in nb_named stands
// for, or NULL: no such class, no name, or a connection of its own.
static const void *root_by_name(const zend_execute_data *ex, const zend_object *obj, const zval *name)
{
	for (const zend_class_entry *ce = obj->ce; ce != NULL; ce = ce->parent) {
		for (size_t i = 0; i < sizeof(nb_named) / sizeof(nb_named[0]); i++) {
			size_t n = strlen(nb_named[i].cls);
			if (ZSTR_LEN(ce->name) != n || memcmp(ZSTR_VAL(ce->name), nb_named[i].cls, n) != 0) {
				continue;
			}
			bool has = name != NULL && Z_TYPE_P(name) == IS_STRING && Z_STRLEN_P(name) > 0;
			if ((!has && !nb_named[i].unnamed) || made_own(ex, nb_named[i].own)) {
				return NULL;
			}
			return named(ce, has ? Z_STRVAL_P(name) : "", has ? Z_STRLEN_P(name) : 0);
		}
	}
	return NULL;
}

void nb_root_born(const zend_execute_data *ex)
{
	if (Z_TYPE(ex->This) != IS_OBJECT || !zend_string_equals_literal_ci(ex->func->common.function_name, "__construct")) {
		return;
	}
	zend_object *obj = Z_OBJ(ex->This);
	const zval *arg = ZEND_CALL_NUM_ARGS(ex) >= 1 ? call_arg(ex, 1) : NULL;
	if (arg != NULL) {
		ZVAL_DEREF(arg);
	}
	nb_root_forget(obj);   // what an object at its address was
	if (arg != NULL && Z_TYPE_P(arg) == IS_OBJECT && of_module(Z_OBJ_P(arg), ex->func->internal_function.module)) {
		set(obj, false, nb_root_of(Z_OBJ_P(arg)));
		return;
	}
	const void *root = root_by_name(ex, obj, arg);
	if (root != NULL) {
		set(obj, false, root);
	}
}

void nb_root_made(const zend_execute_data *ex, const zval *made, const void *conn)
{
	const void *thing;
	bool resource = Z_TYPE_P(made) == IS_RESOURCE;
	if (EG(exception) != NULL) {
		return;
	}
	if (resource) {
		thing = Z_RES_P(made);
	} else if (Z_TYPE_P(made) == IS_OBJECT && of_module(Z_OBJ_P(made), ex->func->internal_function.module)) {
		thing = Z_OBJ_P(made);
	} else {
		return;
	}
	// One that has a root keeps it: what was decided first stays, so that a
	// connection and what was made on it never come apart.
	if (conn != NULL && nb_root_of(thing) == thing) {
		set(thing, resource, conn);
	}
}

void nb_roots_shutdown(void)
{
	table_drop(&roots);
	table_drop(&names);
	closed = true;
}
