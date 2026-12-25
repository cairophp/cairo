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

#include "fiber_local.h"
#include "fibers.h"
#include "switch_guard.h"
#include "world_repeats.h"
#include "worlds.h"

// A world that does not run keeps only the values that are not the declared
// ones, each with the number of its slot: a booted app changes a few dozen
// of its statics in a request, and a world that kept all of them copied and
// freed every one (1,851 in a Laravel app) for each world it made.
typedef struct cairo_world {
	zend_long id;
	uint32_t refs;      // its Cairo\World, and each fiber bound to it
	uint32_t count;     // the values it keeps; 0 while it is live: they are in the slots
	uint32_t room;      // what values and slot have room for
	zval *values;       // those values
	uint32_t *slot;     // the slot of each
	struct cairo_world *next_dead;
} cairo_world;

// All per thread, in the memory of its PHP request, which makes its worlds
// anew (cairo_worlds_request_end() forgets them).
static __thread bool enabled;  // a world was made: the app's statics are slots
static __thread zend_string *runtime_dir;  // Cairo's own classes are not an app's
static __thread zval **slots;  // the static properties
static __thread zend_property_info **infos;  // their declarations
static __thread zval *declared;  // each one's value in a world that has not run with it
static __thread uint32_t nslots, slots_cap;
static __thread uint32_t *unevaluated;  // slots whose declared value is a constant expression still
static __thread uint32_t nunevaluated, unevaluated_cap;
static __thread zend_string **linked;  // names of the classes PHP linked since look()
static __thread uint32_t nlinked, linked_cap;
static __thread HashTable known;  // the classes that look() has seen, and the objects kept
static __thread zend_object **kept;  // objects whose properties are slots too: referenced, so the slots stay
static __thread uint32_t nkept, kept_cap;
static __thread HashTable worlds;  // id -> world, until cairo_world_free()
static __thread HashTable bound;  // fiber context -> the world it runs in; not there: the base
static __thread zend_long last_id;
static __thread cairo_world base;
static __thread cairo_world *live;  // whose values are in the slots; NULL: the base's
static __thread cairo_world *dead;  // unreferenced, freed at the next safe point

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
static void add_slot(zval *slot, zend_property_info *info, const zval *declaration, bool boot)
{
	if (cairo_local_has(slot)) {
		return;  // a value per request already
	}
	if (nslots == slots_cap) {
		uint32_t room = slots_cap == 0 ? 256 : slots_cap * 2;
		slots = safe_erealloc(slots, room, sizeof(*slots), 0);
		infos = safe_erealloc(infos, room, sizeof(*infos), 0);
		declared = safe_erealloc(declared, room, sizeof(*declared), 0);
		slots_cap = room;
	}
	slots[nslots] = slot;
	infos[nslots] = info;
	if (boot) {
		ZVAL_COPY_DEREF(&declared[nslots], slot);
	} else {
		ZVAL_COPY_OR_DUP(&declared[nslots], declaration);
	}
	// An object's property has flags beside its value (uninitialized or
	// unset), which move with the value.
	Z_EXTRA(declared[nslots]) = Z_EXTRA_P(slot);
	if (Z_TYPE(declared[nslots]) == IS_CONSTANT_AST) {
		if (nunevaluated == unevaluated_cap) {
			uint32_t room = unevaluated_cap == 0 ? 32 : unevaluated_cap * 2;
			unevaluated = safe_erealloc(unevaluated, room, sizeof(*unevaluated), 0);
			unevaluated_cap = room;
		}
		unevaluated[nunevaluated++] = nslots;
	}
	nslots++;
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
	ZEND_HASH_MAP_FOREACH_PTR(&ce->properties_info, info) {
		if (!(info->flags & ZEND_ACC_STATIC)) {
			continue;
		}
		const zval *declaration = &ce->default_static_members_table[info->offset];
		if (Z_TYPE_P(declaration) != IS_INDIRECT) {  // an inherited one is its parent's slot
			add_slot(&table[info->offset], info, declaration, boot);
		}
	} ZEND_HASH_FOREACH_END();
}

// PHP linked a class. Its name is kept, not the class: opcache compiles a
// file into classes of its own and then loads other copies of them.
static void class_linked(zend_class_entry *ce, zend_string *name)
{
	if (!enabled || ce->default_static_members_count == 0) {
		return;
	}
	if (nlinked == linked_cap) {
		uint32_t room = linked_cap == 0 ? 64 : linked_cap * 2;
		linked = safe_erealloc(linked, room, sizeof(*linked), 0);
		linked_cap = room;
	}
	linked[nlinked++] = zend_string_copy(name);
}

// The classes linked since the last look get their slots. Before any other
// world runs: until then only the live one has seen them.
static void look(void)
{
	for (uint32_t i = 0; i < nlinked; i++) {
		zend_class_entry *ce = zend_hash_find_ptr(EG(class_table), linked[i]);
		if (ce != NULL) {
			add_class(ce, false);
		}
		zend_string_release(linked[i]);
	}
	nlinked = 0;
}

// The declared value of slot i is a constant expression, which PHP has
// evaluated by now for the world that runs (the first use of the class):
// the same for every other world. No code of the app runs for it, here in
// the middle of a fiber switch: the classes and constants it names are
// loaded since PHP evaluated it, and the notice of a deprecated constant,
// which the app has had, goes nowhere.
static void evaluate(uint32_t i)
{
	zval value;
	bool ok = false;
	ZVAL_COPY(&value, &declared[i]);
	if (EG(exception) == NULL) {
		zval handler;
		int reporting = EG(error_reporting);
		ZVAL_COPY_VALUE(&handler, &EG(user_error_handler));
		ZVAL_UNDEF(&EG(user_error_handler));
		EG(error_reporting) = 0;
		ok = zval_update_constant_ex(&value, infos[i]->ce) == SUCCESS
			&& (!ZEND_TYPE_IS_SET(infos[i]->type) || zend_verify_property_type(infos[i], &value, true));
		EG(error_reporting) = reporting;
		ZVAL_COPY_VALUE(&EG(user_error_handler), &handler);
		if (EG(exception) != NULL) {
			zend_clear_exception();
			ok = false;
		}
	}
	if (!ok) {
		// What the world that runs has: a value of the property's type at least.
		zval_ptr_dtor_nogc(&value);
		ZVAL_COPY_DEREF(&value, slots[i]);
	}
	zval_ptr_dtor_nogc(&declared[i]);
	ZVAL_COPY_VALUE(&declared[i], &value);
}

// The world that runs has evaluated some: none is an expression in the slot
// any more.
static void settle(void)
{
	for (uint32_t n = 0; n < nunevaluated;) {
		uint32_t i = unevaluated[n];
		if (Z_TYPE_P(slots[i]) == IS_CONSTANT_AST) {
			n++;
			continue;
		}
		evaluate(i);
		unevaluated[n] = unevaluated[--nunevaluated];
	}
}

// The values a world keeps while it does not run, with its arrays.
static void free_values(cairo_world *w)
{
	for (uint32_t k = 0; k < w->count; k++) {
		cairo_leave_property(&w->values[k], infos[w->slot[k]]);
		zval_ptr_dtor(&w->values[k]);
	}
	if (w->values != NULL) {
		efree(w->values);
		efree(w->slot);
	}
}

// Values are freed only from PHP functions, never inside a fiber switch,
// where a destructor running PHP code could switch fibers itself.
static void free_dead(void)
{
	while (dead != NULL) {
		cairo_world *w = dead;
		dead = w->next_dead;
		free_values(w);
		efree(w);
	}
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
	w->values = safe_erealloc(w->values, room, sizeof(*w->values), 0);
	w->slot = safe_erealloc(w->slot, room, sizeof(*w->slot), 0);
	w->room = room;
}

// make_room() in the middle of a move: an allocation past memory_limit
// bails out, and then the n values already moved out of their slots go
// back, so the move is undone rather than half done, before the bailout
// goes on (to cairo_switch_guarded(), which raises it again).
static void make_room_moving(cairo_world *out, uint32_t n)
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
	for (uint32_t k = 0; k < n; k++) {
		zval *slot = slots[out->slot[k]];
		zval_ptr_dtor_nogc(slot);   // the copy of the declared value
		*slot = out->values[k];
	}
	zend_bailout();
}

// Moves the values of the world that runs out of the slots, and those of
// next (NULL: the base) in. The world that leaves keeps the values that are
// not the declared ones and leaves the declared ones in their slots, which
// is where the world that comes in starts from: it then puts back the
// values it kept.
static void world_move(cairo_world *next)
{
	if (next == live) {
		return;
	}
	if (nlinked > 0) {
		look();
	}
	if (nunevaluated > 0) {
		settle();
	}
	cairo_world *out = live != NULL ? live : &base;
	cairo_world *in = next != NULL ? next : &base;
	uint32_t n = 0;
	for (uint32_t i = 0; i < nslots; i++) {
		zval *slot = slots[i];
		if (as_declared(slot, &declared[i])) {
			continue;
		}
		if (n == out->room) {
			make_room_moving(out, n);
		}
		out->slot[n] = i;
		out->values[n++] = *slot;  // with the flags of an object's property
		ZVAL_COPY(slot, &declared[i]);
		Z_EXTRA_P(slot) = Z_EXTRA(declared[i]);
	}
	out->count = n;
	for (uint32_t k = 0; k < in->count; k++) {
		uint32_t i = in->slot[k];
		zval *slot = slots[i];
		// A copy of the declared value, which declared[i] holds as well: no
		// destructor runs here.
		zval_ptr_dtor_nogc(slot);
		*slot = in->values[k];
		// It left with the expression, and PHP has evaluated it since, for
		// another world: PHP evaluates a class once.
		if (UNEXPECTED(Z_TYPE_P(slot) == IS_CONSTANT_AST) && Z_TYPE(declared[i]) != IS_CONSTANT_AST) {
			zval_ptr_dtor_nogc(slot);
			ZVAL_COPY(slot, &declared[i]);
		}
	}
	in->count = 0;  // its values are in the slots now
	live = next;
	if (out != &base && out->refs == 0) {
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
	for (uint32_t i = 0; i < nslots; i++) {
		if (slots[i] == slot) {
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
	runtime_dir = zend_string_copy(runtime);
	zend_hash_init(&known, 512, NULL, NULL, 0);
	zend_hash_init(&worlds, 16, NULL, NULL, 0);
	zend_hash_init(&bound, 64, NULL, NULL, 0);
	enabled = true;
	zend_class_entry *ce;
	ZEND_HASH_MAP_FOREACH_PTR(EG(class_table), ce) {
		add_class(ce, true);
	} ZEND_HASH_FOREACH_END();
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
	cairo_world *w = ecalloc(1, sizeof(*w));
	w->id = ++last_id;
	w->refs = 1;
	zend_hash_index_add_new_ptr(&worlds, (zend_ulong)w->id, w);
	RETURN_LONG(w->id);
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
	if (nkept == kept_cap) {
		uint32_t room = kept_cap == 0 ? 256 : kept_cap * 2;
		kept = safe_erealloc(kept, room, sizeof(*kept), 0);
		kept_cap = room;
	}
	GC_ADDREF(obj);
	kept[nkept++] = obj;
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
	ZEND_HASH_FOREACH_VAL(objects, object) {
		ZVAL_DEREF(object);
		if (Z_TYPE_P(object) == IS_OBJECT) {
			keep(Z_OBJ_P(object));
		}
	} ZEND_HASH_FOREACH_END();
	RETURN_LONG((zend_long)nslots);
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
	ZEND_HASH_FOREACH_PTR(&bound, w) {
		release(w);
	} ZEND_HASH_FOREACH_END();
	ZEND_HASH_FOREACH_PTR(&worlds, w) {
		release(w);
	} ZEND_HASH_FOREACH_END();
	free_dead();
	// The values of the world that runs are in the statics, PHP's to free
	// with them: its arrays are only memory.
	cairo_world *runs = live != NULL ? live : &base;
	if (runs->values != NULL) {
		efree(runs->values);
		efree(runs->slot);
	}
	if (live != NULL) {
		efree(live);
		free_values(&base);
	}
	for (uint32_t i = 0; i < nslots; i++) {
		zval_ptr_dtor_nogc(&declared[i]);
	}
	for (uint32_t i = 0; i < nlinked; i++) {
		zend_string_release(linked[i]);
	}
	for (uint32_t i = 0; i < nkept; i++) {
		OBJ_RELEASE(kept[i]);
	}
	if (kept != NULL) {
		efree(kept);
	}
	if (slots != NULL) {
		efree(slots);
		efree(infos);
		efree(declared);
	}
	if (unevaluated != NULL) {
		efree(unevaluated);
	}
	if (linked != NULL) {
		efree(linked);
	}
	zend_string_release(runtime_dir);
	zend_hash_destroy(&known);
	zend_hash_destroy(&worlds);
	zend_hash_destroy(&bound);
	cairo_world_repeats_shutdown();
	cairo_worlds_request_end();
}

void cairo_worlds_request_end(void)
{
	cairo_world_repeats_request_end();
	enabled = false;
	runtime_dir = NULL;
	slots = NULL;
	infos = NULL;
	declared = NULL;
	nslots = slots_cap = 0;
	kept = NULL;
	nkept = kept_cap = 0;
	unevaluated = NULL;
	nunevaluated = unevaluated_cap = 0;
	linked = NULL;
	nlinked = linked_cap = 0;
	last_id = 0;
	base = (cairo_world){0};
	live = dead = NULL;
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
