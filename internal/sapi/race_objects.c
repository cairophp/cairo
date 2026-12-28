// The properties of objects, for the race detector (race.c): a service that
// keeps a request's state in $this is the same mistake as a static that does.
//
// Most objects are one task's from the first to the last use, and a page uses
// their properties many times more often than it uses statics. So the detector
// first asks whose an object is, by its number (its handle): a request's that
// has one task needs no notes. An object is watched from when a second one can
// use it: it was there before the first request, it outlived the request that
// used it, two requests under way use it, or its request started tasks. What
// was done with it before that is not known, so the first two requests that
// share an object made by one of them can go unseen.
//
// A watched object is in a table of weak references, which has PHP say when
// it goes: its notes go with it.

#include <php.h>
#include <Zend/zend_weakrefs.h>
#if PHP_VERSION_ID >= 80400
#include <Zend/zend_lazy_objects.h>
#endif

#include "race_notes.h"
#include "race_change.h"
#include "own.h"

typedef cairo_race_use use;

// Whose an object is: the id of the request that has it to itself, or one of
// these.
#define NOBODYS INT64_C(0)    // used by no task yet
#define SHARED INT64_C(-1)    // watched from its next use on
#define WATCHED INT64_C(-2)   // in the table

typedef struct {
	zend_object *obj;   // borrowed: the table loses it as the object goes
} watched;

#define WATCHED_MAX 65536   // objects of a thread: more are not watched

REQUEST_LIST(int64_t, owners);        // by the number of the object
REQUEST_PTR(HashTable *, objects);    // the object => its watched
REQUEST_FLAG(over);

static void watched_free(zval *v)
{
	watched *w = Z_PTR_P(v);
	if (!over) {
		zend_object *obj = w->obj;
		for (int i = 0; i < obj->ce->default_properties_count; i++) {
			cairo_race_forget_slot(&obj->properties_table[i]);
		}
		list_at(&owners, obj->handle) = NOBODYS;
	}
	mem_drop(w);
}

// The owner of the object with that number, to read or to write. Every object
// that is there when a task first uses one is everybody's.
static int64_t *owner_of(uint32_t handle)
{
	if (list_count(&owners) == 0) {
		for (uint32_t i = 0; i < EG(objects_store).top; i++) {
			const zend_object *obj = EG(objects_store).object_buckets[i];
			int64_t owner = i > 0 && IS_OBJ_VALID(obj) ? SHARED : NOBODYS;
			list_push(&owners, owner);
		}
	}
	while (list_count(&owners) <= handle) {
		list_push(&owners, NOBODYS);
	}
	return &list_at(&owners, handle);
}

static void watch(zend_object *obj)
{
	if (objects == NULL) {
		table_new(&objects, 64, watched_free);
	}
	if (zend_hash_num_elements(objects) >= WATCHED_MAX) {
		return;
	}
	OWN_MEM(watched, made);
	mem_new_zeroed(made, 1);
	mem_at(made, 0).obj = obj;
	zval entry;
	ZVAL_PTR(&entry, mem_give(made));
	zend_weakrefs_hash_add(objects, obj, &entry);
	*owner_of(obj->handle) = WATCHED;
}

// Whether the use of obj by the task of u is one to look at.
static bool shares(zend_object *obj, const use *u)
{
	int64_t *owner = owner_of(obj->handle);
	if (*owner == WATCHED) {
		return true;
	}
	if (u->request == 0) {
		return false;   // the next request that uses it finds whose it is
	}
	bool alone = cairo_race_alone(u);
	if (*owner == NOBODYS) {
		*owner = u->request;
	}
	if (*owner == u->request && alone) {
		return false;
	}
	if (obj->ce->type != ZEND_USER_CLASS || cairo_race_in_runtime(obj->ce->info.user.filename)) {
		return false;
	}
	watch(obj);
	return *owner == WATCHED;
}

void cairo_race_objects_left(int64_t request)
{
	if (over) {
		return;
	}
	for (uint32_t i = 0; i < list_count(&owners); i++) {
		if (list_at(&owners, i) == request) {
			bool there = i < EG(objects_store).top && IS_OBJ_VALID(EG(objects_store).object_buckets[i]);
			list_at(&owners, i) = there ? SHARED : NOBODYS;
		}
	}
}

// ---- an object that changes hands ------------------------------------------

#define PARTS_MAX 64   // of an object, that change hands with it

static void forget(zend_object *obj, uint32_t *left);

// The value of a property: an object that nothing else has is a part of the
// one whose property it is.
static void forget_part(const zval *v, uint32_t *left)
{
	ZVAL_DEREF(v);
	if (Z_TYPE_P(v) == IS_OBJECT && Z_REFCOUNT_P(v) == 1) {
		forget(Z_OBJ_P(v), left);
	} else if (Z_TYPE_P(v) == IS_ARRAY && *left > 0) {
		zval *item;
		EACH_VAL(Z_ARRVAL_P(v), item) {
			if (*left == 0) {
				break;
			}
			--*left;
			ZVAL_DEREF(item);
			if (Z_TYPE_P(item) == IS_OBJECT && Z_REFCOUNT_P(item) == 1) {
				forget(Z_OBJ_P(item), left);
			}
		}
	}
}

static void forget(zend_object *obj, uint32_t *left)
{
	if (*left == 0) {
		return;
	}
	--*left;
	int64_t *owner = owner_of(obj->handle);
	if (*owner == WATCHED) {
		zend_weakrefs_hash_del(objects, obj);
	}
	*owner = NOBODYS;
	for (int i = 0; i < obj->ce->default_properties_count; i++) {
		forget_part(&obj->properties_table[i], left);
	}
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_race_handed_on, 0, 0, 1)
	ZEND_ARG_INFO(0, thing)
ZEND_END_ARG_INFO()

// cairo_race_handed_on(mixed $thing): one task is done with it and the next
// has it to itself (a pool's connection): what is noted of it is forgotten.
static PHP_FUNCTION(cairo_race_handed_on)
{
	zval *thing;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_ZVAL(thing)
	ZEND_PARSE_PARAMETERS_END();
	// Nothing is noted with the detector off, nor before the first use.
	if (Z_TYPE_P(thing) == IS_OBJECT && list_count(&owners) > 0 && !over) {
		uint32_t left = PARTS_MAX;
		forget(Z_OBJ_P(thing), &left);
	}
}

static const zend_function_entry handover_functions[] = {
	PHP_FE(cairo_race_handed_on, arginfo_cairo_race_handed_on)
	PHP_FE_END
};

// In every server and script, with the detector or without: Cairo's own
// PHP code calls the function.
const cairo_extension cairo_race_handover = {
	.functions = handover_functions,
};

// ---- the opcodes ------------------------------------------------------------

// The object whose property the opcode is about to use, or NULL.
static zend_object *object_of(zend_execute_data *execute_data, const zend_op *op)
{
	if (op->op1_type == IS_UNUSED) {
		return Z_TYPE(EX(This)) == IS_OBJECT ? Z_OBJ(EX(This)) : NULL;
	}
	if (op->op1_type == IS_CONST) {
		return NULL;
	}
	const zval *v = EX_VAR(op->op1.var);
	ZVAL_DEINDIRECT(v);
	ZVAL_DEREF(v);
	return Z_TYPE_P(v) == IS_OBJECT ? Z_OBJ_P(v) : NULL;
}

// The property of obj that the opcode names, and its declaration, with
// nothing loaded, called or thrown; NULL for one that no class declares or
// that the code may not use. The opcode's handler keeps what it found in the
// function's cache, where the class and the place of the property in its
// objects follow one another.
static const zval *slot_in(zend_object *obj, zend_execute_data *execute_data, const zend_op *op, uint32_t cache, const zend_property_info **info)
{
	const zend_class_entry *ce = obj->ce;
	if (op->op2_type == IS_CONST && CACHED_PTR(cache) == ce) {
		uintptr_t offset = (uintptr_t)CACHED_PTR(cache + sizeof(void *));
		if (!IS_VALID_PROPERTY_OFFSET(offset)) {
			return NULL;
		}
		*info = ce->properties_info_table[OBJ_PROP_TO_NUM(offset)];
		return OBJ_PROP(obj, offset);
	}
	const zval *name = op->op2_type == IS_CONST ? cairo_race_constant(op, op->op2) : EX_VAR(op->op2.var);
	ZVAL_DEREF(name);
	if (Z_TYPE_P(name) != IS_STRING) {
		return NULL;
	}
	// unsafe: PHP 8.1 and 8.2 have the class without the const, and only read it.
	const zend_property_info *found = zend_get_property_info((zend_class_entry *)unsafe_not_const(ce), Z_STR_P(name), 1);
	if (found == NULL || found == ZEND_WRONG_PROPERTY_INFO || (found->flags & ZEND_ACC_STATIC)
		|| !IS_VALID_PROPERTY_OFFSET(found->offset)) {
		return NULL;
	}
	*info = found;
	return OBJ_PROP(obj, found->offset);
}

// Whether the opcode's use of an object's property is one to follow: u is
// then filled.
static bool follows(zend_execute_data *ex, uint32_t cache, use *u)
{
	zend_object *obj = object_of(ex, ex->opline);
	if (obj == NULL || !cairo_race_begins(ex, u) || !shares(obj, u)) {
		return false;
	}
#if PHP_VERSION_ID >= 80400
	if (zend_object_is_lazy(obj)) {
		return false;   // the use makes the object, or is another's
	}
#endif
	const zend_property_info *info = NULL;
	const zval *slot = slot_in(obj, ex, ex->opline, cache, &info);
	if (slot == NULL || info == NULL) {
		return false;
	}
#if PHP_VERSION_ID >= 80400
	if (info->hooks != NULL) {
		return false;
	}
#endif
	cairo_race_at(u, slot, info, true);
	return cairo_race_follows(u);
}

static int on_read(zend_execute_data *ex)
{
	const zend_op *op = ex->opline;
	use u;
	if (follows(ex, op->extended_value & ~ZEND_FETCH_OBJ_FLAGS, &u)) {
		// An argument that the function takes by reference is its to change.
		if (op->opcode == ZEND_FETCH_OBJ_FUNC_ARG && (ZEND_CALL_INFO(ex->call) & ZEND_CALL_SEND_ARG_BY_REF)
			&& Z_TYPE_P(u.slot) != IS_OBJECT && !cairo_race_only_moves(ex)) {
			cairo_race_changed(&u);
		} else {
			cairo_race_read(&u);
		}
	}
	return cairo_race_go_on(ex);
}

static int on_change(zend_execute_data *ex)
{
	const zend_op *op = ex->opline;
	bool fetch = op->opcode == ZEND_FETCH_OBJ_W || op->opcode == ZEND_FETCH_OBJ_RW || op->opcode == ZEND_FETCH_OBJ_UNSET;
	uint32_t cache = op->opcode == ZEND_ASSIGN_OBJ_OP ? (op + 1)->extended_value : op->extended_value & ~ZEND_FETCH_OBJ_FLAGS;
	use u;
	if (follows(ex, cache, &u)) {
		// What is written into an object leaves the property as it is.
		if (fetch && (Z_TYPE_P(u.slot) == IS_OBJECT || cairo_race_only_moves(ex))) {
			cairo_race_read(&u);
		} else {
			cairo_race_changed(&u);
		}
	}
	return cairo_race_go_on(ex);
}

static int on_assign(zend_execute_data *execute_data)
{
	const zend_op *op = EX(opline), *data = op + 1;
	use u;
	if (!follows(execute_data, op->extended_value & ~ZEND_FETCH_OBJ_FLAGS, &u)) {
		return cairo_race_go_on(execute_data);
	}
	uint64_t mark = 0;
	if (op->opcode == ZEND_UNSET_OBJ) {
		mark = cairo_race_mark(&EG(uninitialized_zval));
	} else if (op->opcode == ZEND_ASSIGN_OBJ) {
		const zval *value = data->op1_type == IS_CONST ? cairo_race_constant(data, data->op1) : EX_VAR(data->op1.var);
		if (cairo_race_refused(execute_data, cairo_race_info(&u), value)) {
			return cairo_race_go_on(execute_data);
		}
		mark = cairo_race_assigned_mark(cairo_race_info(&u), value);
	}
	cairo_race_assigned(&u, mark, cairo_race_mark(u.slot));
	return cairo_race_go_on(execute_data);
}

// The number that the object about to be made gets may have been another
// request's. An object that PHP's C code makes is not seen here: it is then
// watched for nothing at most.
static int on_new(zend_execute_data *ex)
{
	int next = EG(objects_store).free_list_head;
	if (next > 0 && (uint32_t)next < list_count(&owners)) {
		list_at(&owners, (uint32_t)next) = NOBODYS;
	}
	return cairo_race_go_on(ex);
}

void cairo_race_objects_startup(void)
{
	static const uint8_t reads[] = {ZEND_FETCH_OBJ_R, ZEND_FETCH_OBJ_IS, ZEND_FETCH_OBJ_FUNC_ARG, ZEND_ISSET_ISEMPTY_PROP_OBJ};
	static const uint8_t changes[] = {ZEND_FETCH_OBJ_W, ZEND_FETCH_OBJ_RW, ZEND_FETCH_OBJ_UNSET, ZEND_ASSIGN_OBJ_OP,
		ZEND_PRE_INC_OBJ, ZEND_PRE_DEC_OBJ, ZEND_POST_INC_OBJ, ZEND_POST_DEC_OBJ};
	static const uint8_t assigns[] = {ZEND_ASSIGN_OBJ, ZEND_ASSIGN_OBJ_REF, ZEND_UNSET_OBJ};
	static const uint8_t news[] = {ZEND_NEW, ZEND_CLONE};
	cairo_race_handle(reads, sizeof(reads), on_read);
	cairo_race_handle(changes, sizeof(changes), on_change);
	cairo_race_handle(assigns, sizeof(assigns), on_assign);
	cairo_race_handle(news, sizeof(news), on_new);
}

void cairo_race_objects_shutdown(void)
{
	over = true;
	if (CG(unclean_shutdown)) {
		return;   // PHP drops the memory as it is, and an object that still goes finds over set
	}
	if (objects != NULL) {
		watched *w;
		EACH_PTR(objects, w) {
			zend_weakrefs_hash_del(objects, w->obj);
		}
	}
	table_drop(&objects);
	list_drop(&owners);
}
