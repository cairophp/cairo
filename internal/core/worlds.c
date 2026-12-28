// Worlds. A world is a set of values for the static properties of the app's
// classes: while a fiber that runs in world W runs, the properties hold W's
// values, and those of the other worlds wait in their arrays. A booted app
// of a framework keeps its state in statics (its container, its facades,
// what its packages remember), so a thread that runs several booted apps
// side by side gives each a world, and each app finds what it left there,
// as it would in a worker process of its own.
//
// There is no list of properties. PHP tells of every class it links
// (zend_observer_class_linked), and each static property that a class of
// the app declares becomes a slot, as a registered static is one in
// fiber_local.c. A world has a value for a slot once it has run with it;
// until then the slot's is the declared one. The base world is the
// thread's own: what the statics held when the first world was made, and
// where the code outside every world runs.
//
// The declared properties of the objects that the thread keeps
// (cairo_world_keep()) are slots as well, with what they held then as the
// value every world starts with: one booted app for all the requests of a
// thread, each in a world, instead of a booted app for each.
//
// A fiber runs in the world it was bound to, a task in that of the code
// that started it. At a switch to a fiber of another world the values move,
// zval by zval. The scheduler's loop, on PHP's main context, runs no code
// of an app, so a switch to it moves nothing: a thread that goes on with
// the world it ran before has moved nothing at all.

#include <php.h>
#include <zend_exceptions.h>
#include <zend_fibers.h>
#include <zend_observer.h>

#include "extension.h"
#include "fiber_local.h"
#include "fibers.h"
#include "switch_guard.h"
#include "world_repeats.h"
#include "worlds.h"
#include "own.h"

// A world that does not run keeps only the values that are not the declared
// ones, each with the number of its slot: a booted app changes a few dozen
// of its statics in a request, and a world that kept all of them copied and
// freed every one (1,851 in a Laravel app) for each world it made.
typedef struct cairo_world {
	zend_long id;
	uint32_t refs;        // its Cairo\World, and each fiber bound to it
	uint32_t room;        // what both lists have room for, so a move grows neither halfway
	LIST(zval) values;    // the values it keeps; none while it is live: they are in the slots
	LIST(uint32_t) slot;  // the slot of each
	struct cairo_world *next_dead;
} cairo_world;

// All per thread, in the memory of its PHP request, which makes its worlds
// anew: the request's end forgets them.
REQUEST_FLAG(enabled);  // a world was made: the app's statics are slots
REQUEST_PTR(zend_string *, runtime_dir);  // Cairo's own classes are not an app's
// The static properties, their declarations, and each one's value in a
// world that has not run with it: three lists of one length.
REQUEST_LIST(zval *, slots);
REQUEST_LIST(zend_property_info *, infos);
REQUEST_LIST(zval, declared);
REQUEST_LIST(uint32_t, unevaluated);  // slots whose declared value is a constant expression still
REQUEST_LIST(zend_string *, linked);  // names of the classes PHP linked since look()
static __thread HashTable known;  // the classes that look() has seen, and the objects kept
REQUEST_LIST(zend_object *, kept);  // objects whose properties are slots too: referenced, so the slots stay
static __thread HashTable worlds;  // id -> world, until cairo_world_free()
static __thread HashTable bound;  // fiber context -> the world it runs in; not there: the base
REQUEST_PTR(zend_long, last_id);
REQUEST_STRUCTS(cairo_world, base, 1);
REQUEST_PTR(cairo_world *, live);  // whose values are in the slots; NULL: the base's
REQUEST_PTR(cairo_world *, dead);  // unreferenced, freed at the next safe point

static zend_ulong key_of(const void *p)
{
	return (zend_ulong)(uintptr_t)p >> 3;
}

static bool cairo_own_class(const zend_class_entry *ce)
{
	const zend_string *file = ce->info.user.filename;
	return file != NULL && ZSTR_LEN(file) > ZSTR_LEN(runtime_dir)
		&& ZSTR_VAL(file)[ZSTR_LEN(runtime_dir)] == '/'
		&& memcmp(ZSTR_VAL(file), ZSTR_VAL(runtime_dir), ZSTR_LEN(runtime_dir)) == 0;
}

// A static property becomes a slot. boot: the class was there before the
// first world, and what its static holds now is where every world starts,
// as a request starts with a registered static's boot value. A class that
// came later starts as declared: the value in the slot is that of the world
// that loaded it.
static void add_slot(zval *slot, zend_property_info *info, zval *declaration, bool boot)
{
	if (cairo_local_has(slot)) {
		return;  // a value per request already
	}
	// Room in every list first: one that cannot grow is a fatal error, which
	// leaves the three of one length and no slot that is not listed.
	uint32_t n = list_count(&declared);
	list_reserve(&slots, (size_t)n + 1);
	list_reserve(&infos, (size_t)n + 1);
	list_reserve(&declared, (size_t)n + 1);
	list_reserve(&unevaluated, (size_t)list_count(&unevaluated) + 1);
	zval none;
	ZVAL_UNDEF(&none);
	list_push(&slots, slot);
	list_push(&infos, info);
	list_push(&declared, none);
	zval *value = &list_at(&declared, n);
	if (boot) {
		zval *from = slot;
		ZVAL_DEREF(from);
		val_share(value, from);
	} else {
		// Counted, never duplicated: PHP duplicates what the process keeps,
		// which no class of an app declares.
		val_share(value, declaration);
	}
	// An object's property has flags beside its value (uninitialized or
	// unset), which move with the value.
	Z_EXTRA_P(value) = Z_EXTRA_P(slot);
	if (Z_TYPE_P(value) == IS_CONSTANT_AST) {
		list_push(&unevaluated, n);
	}
}

static void add_class(zend_class_entry *ce, bool boot)
{
	if (ce->type != ZEND_USER_CLASS || !(ce->ce_flags & ZEND_ACC_LINKED)
			|| ce->default_static_members_count == 0 || cairo_own_class(ce)
			|| zend_hash_index_add_empty_element(&known, key_of(ce)) == NULL) {
		return;
	}
	// PHP makes the table at the first use of a static: the same table now.
	zend_class_init_statics(ce);
	zval *table = CE_STATIC_MEMBERS(ce);
	zend_property_info *info;
	EACH_PTR(&ce->properties_info, info) {
		if (!(info->flags & ZEND_ACC_STATIC)) {
			continue;
		}
		zval *declaration = &ce->default_static_members_table[info->offset];
		if (Z_TYPE_P(declaration) != IS_INDIRECT) {  // an inherited one is its parent's slot
			add_slot(&table[info->offset], info, declaration, boot);
		}
	}
}

// PHP linked a class. Its name is kept, not the class: opcache compiles a
// file into classes of its own and then loads other copies of them.
static void class_linked(zend_class_entry *ce, zend_string *name)
{
	if (!enabled || ce->default_static_members_count == 0) {
		return;
	}
	zend_string *none = NULL;
	list_push(&linked, none);
	str_share(&list_at(&linked, list_count(&linked) - 1), name);
}

// The classes linked since the last look get their slots. Before any other
// world runs: until then only the live one has seen them. A name leaves the
// list before its class is looked at, so a look that a fatal error ended
// left no name to let go of twice.
static zend_never_inline void look(void)
{
	for (uint32_t i = 0; i < list_count(&linked); i++) {
		OWN_STR(name);
		str_move(&name, &list_at(&linked, i));
		zend_class_entry *ce = str_of(&name) != NULL ? zend_hash_find_ptr(EG(class_table), str_of(&name)) : NULL;
		if (ce != NULL) {
			add_class(ce, false);
		}
	}
	list_cut(&linked, 0);
}

static void set_aside(zval *value, uint32_t i);

// The declared value of slot i is a constant expression, which PHP has
// evaluated by now for the world that runs (the first use of the class):
// the same for every other world. No code of the app runs for it, here in
// the middle of a fiber switch: the classes and constants it names are
// loaded since PHP evaluated it, and the notice of a deprecated constant,
// which the app has had, goes nowhere.
static void evaluate(uint32_t i)
{
	zend_property_info *info = list_at(&infos, i);
	OWN_VAL(value);
	bool ok = false;
	val_share(&value, &list_at(&declared, i));
	if (EG(exception) == NULL) {
		zval handler;
		ZVAL_UNDEF(&handler);
		int reporting = EG(error_reporting);
		val_swap(&handler, &EG(user_error_handler));
		EG(error_reporting) = 0;
		ok = zval_update_constant_ex(val_of(&value), info->ce) == SUCCESS
			&& (!ZEND_TYPE_IS_SET(info->type) || zend_verify_property_type(info, val_of(&value), true));
		EG(error_reporting) = reporting;
		val_swap(&handler, &EG(user_error_handler));
		if (EG(exception) != NULL) {
			zend_clear_exception();
			ok = false;
		}
	}
	if (!ok) {
		// What the world that runs has: a value of the property's type at least.
		set_aside(val_of(&value), i);
		zval *from = list_at(&slots, i);
		ZVAL_DEREF(from);
		val_share(&value, from);
	}
	// The expression leaves with `value`: it holds no object and is no root
	// of the collector's, so letting go of it runs nothing.
	val_swap(&value, &list_at(&declared, i));
}

// The world that runs has evaluated some: none is an expression in the slot
// any more.
static zend_never_inline void settle(void)
{
	for (uint32_t n = 0; n < list_count(&unevaluated);) {
		uint32_t i = list_at(&unevaluated, n);
		if (Z_TYPE_P(list_at(&slots, i)) == IS_CONSTANT_AST) {
			n++;
			continue;
		}
		evaluate(i);
		list_take(&unevaluated, n);
	}
}

// The values a world keeps while it does not run, with its lists. By the
// world's own count: nothing reaches a dead world, so a destructor that
// runs here changes neither list.
static void free_values(cairo_world *w)
{
	for (uint32_t k = 0; k < list_count(&w->values); k++) {
		zval *value = &list_at(&w->values, k);
		cairo_leave_property(value, list_at(&infos, list_at(&w->slot, k)));
		val_drop(value);
	}
	list_drop(&w->values);
	list_drop(&w->slot);
}

// Values are freed only from PHP functions, never inside a fiber switch,
// where a destructor running PHP code could switch fibers itself.
static void free_dead(void)
{
	while (dead != NULL) {
		cairo_world *w = dead;
		dead = w->next_dead;
		free_values(w);
		mem_drop(w);
	}
}

// A value that leaves inside a fiber switch and that nothing else is known
// to hold: letting go of it could run a destructor or the collector. It
// waits in a world of its own, dead from the start, for the next
// free_dead().
static zend_never_inline void set_aside(zval *value, uint32_t i)
{
	if (!Z_REFCOUNTED_P(value)) {
		val_drop(value);
		return;
	}
	OWN_MEM(cairo_world, made);
	mem_new_zeroed(made, 1);
	cairo_world *w = &mem_at(made, 0);
	zval none;
	ZVAL_UNDEF(&none);
	list_push(&w->slot, i);
	list_push(&w->values, none);
	val_move(&list_at(&w->values, 0), value);
	w->next_dead = dead;
	dead = mem_give(made);
}

static void release(cairo_world *w)
{
	if (w == NULL || --w->refs > 0 || w == live) {
		return;  // a live one is queued when its values have moved out
	}
	w->next_dead = dead;
	dead = w;
}

// Whether a slot holds its declared value: the same type, flags and value,
// and so the same array, string or object, which a world that comes back
// gets again as a copy of the declared one. An array or a string that two
// hold is separated before it is written, so the declared one never changes.
static bool as_declared(const zval *slot, const zval *declared_value)
{
	return Z_TYPE_INFO_P(slot) == Z_TYPE_INFO_P(declared_value)
		&& Z_EXTRA_P(slot) == Z_EXTRA_P(declared_value)
		&& (Z_TYPE_P(slot) <= IS_TRUE || memcmp(&slot->value, &declared_value->value, sizeof(slot->value)) == 0);
}

// The room counts once both lists have it: an allocation past memory_limit
// leaves here as a fatal error, and the world is still used on the way out
// of the thread's PHP, by its old room then.
// The tests' binary defines it (test/probe/world_fault.go) to fail an
// allocation of a world on purpose, as one past memory_limit does, which
// no test can make happen at a chosen moment; no other binary has it.
extern bool cairo_worlds_test_room_fault(void) __attribute__((weak));

static void make_room(cairo_world *w)
{
	if (cairo_worlds_test_room_fault != NULL && cairo_worlds_test_room_fault()) {
		zend_error_noreturn(E_ERROR, "a fatal error growing a world, made by a test");
	}
	uint32_t room = w->room == 0 ? 32 : w->room * 2;
	list_reserve(&w->values, room);
	list_reserve(&w->slot, room);
	w->room = room;
}

// make_room() in the middle of a move: an allocation past memory_limit
// bails out, and then the values already moved out of their slots go back,
// so the move is undone rather than half done, before the bailout goes on
// (to cairo_switch_guarded(), which raises it again).
static zend_never_inline void make_room_moving(cairo_world *out)
{
	bool failed = false;
	zend_try {
		make_room(out);
	} zend_catch {
		failed = true;
	} zend_end_try();
	if (!failed) {
		return;
	}
	for (uint32_t k = 0; k < list_count(&out->values); k++) {
		zval *slot = list_at(&slots, list_at(&out->slot, k));
		zval *value = &list_at(&out->values, k);
		val_unshare(slot);  // the copy of the declared value, which the declared one holds too
		val_move(slot, value);
		Z_EXTRA_P(slot) = Z_EXTRA_P(value);
	}
	list_cut(&out->values, 0);
	list_cut(&out->slot, 0);
	zend_bailout();
}

// The values that are not the declared ones leave their slots for the world
// that leaves, each with the number of its slot, and the declared ones take
// their places, which is where the world that comes in starts from.
static void values_out(zval *const *slot_of, size_t count, zval *declared_of, size_t declared_count, cairo_world *out)
{
	count = MIN(count, declared_count);
	zval none;
	ZVAL_UNDEF(&none);
	for (size_t i = 0; i < count; i++) {
		zval *slot = slot_of[i];
		zval *declared_value = &declared_of[i];
		if (as_declared(slot, declared_value)) {
			continue;
		}
		uint32_t n = list_count(&out->values);
		if (n == out->room) {
			make_room_moving(out);
		}
		list_push(&out->slot, (uint32_t)i);
		list_push(&out->values, none);
		zval *value = &list_at(&out->values, n);
		val_move(value, slot);
		Z_EXTRA_P(value) = Z_EXTRA_P(slot);  // with the flags of an object's property
		val_share(slot, declared_value);
		Z_EXTRA_P(slot) = Z_EXTRA_P(declared_value);
	}
}

// The world that comes in puts back the values it kept, each over the
// declared one that waits in its slot.
static void values_in(cairo_world *in)
{
	uint32_t count = list_count(&in->values);
	for (uint32_t k = 0; k < count; k++) {
		uint32_t i = list_at(&in->slot, k);
		zval *slot = list_at(&slots, i);
		zval *value = &list_at(&in->values, k);
		// A copy of the declared value, which the declared one holds as
		// well: nothing is freed, and no destructor runs here.
		val_unshare(slot);
		val_move(slot, value);
		Z_EXTRA_P(slot) = Z_EXTRA_P(value);
		// It left with the expression, and PHP has evaluated it since, for
		// another world: PHP evaluates a class once. The expression that
		// goes holds no object and is no root of the collector's.
		if (UNEXPECTED(Z_TYPE_P(slot) == IS_CONSTANT_AST) && Z_TYPE(list_at(&declared, i)) != IS_CONSTANT_AST) {
			val_share(slot, &list_at(&declared, i));
		}
	}
	list_cut(&in->values, 0);  // its values are in the slots now
	list_cut(&in->slot, 0);
}

// Moves the values of the world that runs out of the slots, and those of
// next (NULL: the base) in.
static void world_move(cairo_world *next)
{
	if (next == live) {
		return;
	}
	if (list_count(&linked) > 0) {
		look();
	}
	if (list_count(&unevaluated) > 0) {
		settle();
	}
	cairo_world *out = live != NULL ? live : base;
	cairo_world *in = next != NULL ? next : base;
	values_out(list_span(&slots), list_span(&declared), out);
	values_in(in);
	live = next;
	if (out != base && out->refs == 0) {
		out->next_dead = dead;
		dead = out;
	}
}

static cairo_world *world_of(const zend_fiber_context *ctx)
{
	return zend_hash_index_find_ptr(&bound, key_of(ctx));
}

// The world of the code that runs. A fiber that the app made itself (new
// Fiber) is bound to none: it runs in that of the code that resumed it,
// which is the live one.
static cairo_world *running(void)
{
	const zend_fiber_context *ctx = EG(current_fiber_context);
	if (ctx == EG(main_fiber_context) || cairo_fiber_bound(ctx)) {
		return world_of(ctx);
	}
	return live;
}

static void world_bind(zend_fiber_context *ctx, cairo_world *w)
{
	cairo_world *old = world_of(ctx);
	if (old != w) {
		if (w != NULL) {
			w->refs++;
			zend_hash_index_update_ptr(&bound, key_of(ctx), w);
		} else {
			zend_hash_index_del(&bound, key_of(ctx));
		}
		release(old);
	}
	if (ctx == EG(current_fiber_context)) {
		world_move(w);
	}
}

void cairo_world_bind_fiber(zend_fiber_context *ctx, bool inherit)
{
	if (!enabled) {
		return;
	}
	free_dead();
	world_bind(ctx, inherit ? running() : NULL);
}

bool cairo_worlds_on(void)
{
	return enabled;
}

bool cairo_world_has(const zval *slot)
{
	for (uint32_t i = 0; i < list_count(&slots); i++) {
		if (list_at(&slots, i) == slot) {
			return true;
		}
	}
	return false;
}

static void world_move_to(void *next)
{
	world_move(next);
}

static void world_switch(zend_fiber_context *from, zend_fiber_context *to)
{
	(void)from;
	if (!enabled) {
		return;
	}
	cairo_world *next = world_of(to);
	// Bound to no context: the scheduler's loop, which runs no code of an
	// app and leaves the values where they are, or a fiber that the app
	// made, which runs with those of the code that resumed it.
	if (next == NULL && !cairo_fiber_bound(to)) {
		return;
	}
	if (next == live) {
		return;  // its values are in the slots
	}
	// Its allocations can fail, and no fatal error may leave a fiber switch.
	cairo_switch_guarded(world_move_to, next);
}

static void world_fiber_destroyed(zend_fiber_context *ctx)
{
	if (!enabled) {
		return;
	}
	cairo_world *w = world_of(ctx);
	if (w != NULL) {
		zend_hash_index_del(&bound, key_of(ctx));
		release(w);
	}
}

// The thread's statics are slots from now on, with what they hold as the
// base world's values.
static void enable(zend_string *runtime)
{
	str_share(&runtime_dir, runtime);
	zend_hash_init(&known, 512, NULL, NULL, 0);
	zend_hash_init(&worlds, 16, NULL, NULL, 0);
	zend_hash_init(&bound, 64, NULL, NULL, 0);
	enabled = true;
	list_reserve(&slots, 256);
	list_reserve(&infos, 256);
	list_reserve(&declared, 256);
	zend_class_entry *ce;
	EACH_PTR(EG(class_table), ce) {
		add_class(ce, true);
	}
}

// cairo_world_new(string $runtime): int
// A new world, in which every static is as declared (as it was when the
// first world was made, for a class the thread had by then). $runtime is the
// directory of Cairo's own PHP files, whose classes are the thread's.
PHP_FUNCTION(cairo_world_new)
{
	zend_string *runtime;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_STR(runtime)
	ZEND_PARSE_PARAMETERS_END();
#if PHP_VERSION_ID < 80200
	// PHP tells of the classes it links from 8.2 on.
	zend_throw_error(NULL, "Cairo\\World needs PHP 8.2 or later");
	RETURN_THROWS();
#else
	if (!enabled) {
		enable(runtime);
	}
	free_dead();
	OWN_MEM(cairo_world, made);
	mem_new_zeroed(made, 1);
	zend_long id = ++last_id;
	mem_at(made, 0).id = id;
	mem_at(made, 0).refs = 1;
	zend_hash_index_add_new_ptr(&worlds, (zend_ulong)id, mem_give(made));
	RETURN_LONG(id);
#endif
}

// An object's declared properties become slots, with what they hold now as
// the value every world starts with. The thread keeps a reference, so the
// slots point into an object that is there. Not an object of PHP's own
// classes or an enum case (their state is not in properties, or is nobody's
// to change), not one of Cairo's, and not a lazy one, whose properties are
// its initializer's to fill. Dynamic properties are a table of the object,
// which every world shares.
static void keep(zend_object *obj)
{
	zend_class_entry *ce = obj->ce;
	if (ce->type != ZEND_USER_CLASS || ce->default_properties_count == 0
			|| (ce->ce_flags & ZEND_ACC_ENUM) || cairo_own_class(ce)
#if PHP_VERSION_ID >= 80400
			|| zend_object_is_lazy(obj)
#endif
			|| zend_hash_index_add_empty_element(&known, key_of(obj)) == NULL) {
		return;
	}
	zend_object *none = NULL;
	list_push(&kept, none);
	obj_share(&list_at(&kept, list_count(&kept) - 1), obj);
	for (int i = 0; i < ce->default_properties_count; i++) {
		zend_property_info *info = ce->properties_info_table[i];
		if (info != NULL) {
			add_slot(OBJ_PROP_NUM(obj, i), info, NULL, true);
		}
	}
}

// cairo_world_keep(string $runtime, array $objects): int
// One booted app for all the requests of a thread: from now on each world
// has its own values for the declared properties of $objects, and starts
// with what they hold now, as it starts with what the statics held when the
// first world was made. Only outside every world, where the app was booted:
// there the slots hold the base world's values, which are the ones to start
// from. Returns how many slots the thread has.
PHP_FUNCTION(cairo_world_keep)
{
	zend_string *runtime;
	HashTable *objects;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_STR(runtime)
		Z_PARAM_ARRAY_HT(objects)
	ZEND_PARSE_PARAMETERS_END();
#if PHP_VERSION_ID < 80200
	zend_throw_error(NULL, "Cairo\\World needs PHP 8.2 or later");
	RETURN_THROWS();
#else
	if (!enabled) {
		enable(runtime);
	}
	if (live != NULL || running() != NULL) {
		zend_throw_error(NULL, "Cairo\\World::keep() is for the code outside every world");
		RETURN_THROWS();
	}
	zval *object;
	EACH_VAL(objects, object) {
		ZVAL_DEREF(object);
		if (Z_TYPE_P(object) == IS_OBJECT) {
			keep(Z_OBJ_P(object));
		}
	}
	RETURN_LONG((zend_long)list_count(&slots));
#endif
}

// cairo_world_free(int $world): void. Its Cairo\World is gone: its values
// are freed once no fiber runs in it any more.
PHP_FUNCTION(cairo_world_free)
{
	zend_long id;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(id)
	ZEND_PARSE_PARAMETERS_END();
	if (!enabled) {
		return;
	}
	cairo_world *w = zend_hash_index_find_ptr(&worlds, (zend_ulong)id);
	if (w != NULL) {
		zend_hash_index_del(&worlds, (zend_ulong)id);
		release(w);
	}
	free_dead();
}

// cairo_world_enter(int $world): int. The code that runs is in $world from
// now on (0, or one that is gone: in none), with its statics. Returns the
// world it was in, to enter again on the way out.
PHP_FUNCTION(cairo_world_enter)
{
	zend_long id;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(id)
	ZEND_PARSE_PARAMETERS_END();
	if (!enabled) {
		RETURN_LONG(0);
	}
	free_dead();
	const cairo_world *was = running();
	zend_long was_id = was != NULL ? was->id : 0;
	world_bind(EG(current_fiber_context), id != 0 ? zend_hash_index_find_ptr(&worlds, (zend_ulong)id) : NULL);
	RETURN_LONG(was_id);
}

void cairo_worlds_shutdown(void)
{
	if (!enabled || CG(unclean_shutdown)) {
		return;
	}
	// Every world but the live one is dead once nothing refers to it: its
	// Cairo\World is PHP's to free after this, and no fiber is left.
	cairo_world *w;
	EACH_PTR(&bound, w) {
		release(w);
	}
	EACH_PTR(&worlds, w) {
		release(w);
	}
	free_dead();
	// The values of the world that runs are in the statics, PHP's to free
	// with them: its lists are only memory.
	cairo_world *runs = live != NULL ? live : base;
	list_drop(&runs->values);
	list_drop(&runs->slot);
	if (live != NULL) {
		mem_drop(live);
		free_values(base);
	}
	for (uint32_t i = 0; i < list_count(&declared); i++) {
		val_drop(&list_at(&declared, i));
	}
	for (uint32_t i = 0; i < list_count(&linked); i++) {
		str_drop(&list_at(&linked, i));
	}
	for (uint32_t i = 0; i < list_count(&kept); i++) {
		obj_drop(&list_at(&kept, i));
	}
	list_drop(&kept);
	list_drop(&slots);
	list_drop(&infos);
	list_drop(&declared);
	list_drop(&unevaluated);
	list_drop(&linked);
	str_drop(&runtime_dir);
	table_end(&known);
	table_end(&worlds);
	table_end(&bound);
	cairo_world_repeats_shutdown();
	// PHP code still runs after this, and starts with no world.
	request_forget(enabled);
	request_forget(runtime_dir);
	request_forget(slots);
	request_forget(infos);
	request_forget(declared);
	request_forget(unevaluated);
	request_forget(linked);
	request_forget(kept);
	request_forget(last_id);
	request_forget(base);
	request_forget(live);
	request_forget(dead);
}

void cairo_worlds_startup(void)
{
#if PHP_VERSION_ID >= 80200
	zend_observer_fiber_switch_register(world_switch);
	zend_observer_fiber_destroy_register(world_fiber_destroyed);
	zend_observer_class_linked_register(class_linked);
	cairo_world_repeats_startup();
#endif
}
