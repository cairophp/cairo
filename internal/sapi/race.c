// The race detector: `cairo serve --race`, App::detectRaces().
//
// The tasks of a PHP thread share its static properties and the objects that
// live longer than a request, and another task runs whenever one waits, or
// its time slice ends. The detector watches each use of a static property of
// the app's classes, and of the properties of the objects that more than one
// task uses (race_objects.c), in handlers of its own for the opcodes that PHP
// compiles them to, and reports two mistakes, a property once, with the three
// lines of code that make it one:
//
//   A stale write: a task read a property, another task changed it, and the
//   first one writes a value that it made of what it had read. The other
//   change is lost. That the value is made of what was read cannot be seen:
//   it is taken for that in the first write after the read. A later one
//   counts only when it puts back the value that the task had read, because a
//   task that sets a property, uses it and waits, again and again, takes
//   nothing from the others.
//
//   Another request's value: a request gave a property a value of its own,
//   another request gave it another, and the first one uses it: a request's
//   state in a static or in a service.
//
// It looks at what happened and not at what could have happened: a mistake
// that no request made while it was on is not found. What it reports did
// happen, so it says nothing where a value is one for all requests: a
// counter (++), a list that requests add to, a cache made twice with the
// same content.
//
// It does not see a property that no class declares, a global, a static
// variable of a function, a write through a reference that was taken to a
// property, or C code. A static that is each request's own
// (Cairo\RequestLocal) is not watched, and neither is a thread with worlds
// (Cairo\World), where each request has values of its own.
//
// PHP keeps a handler for an opcode in the code it compiles, so the
// handlers are there before any PHP code is, and PHP's JIT, which knows
// nothing of them, has to be off. Nothing of this file runs in a server
// that was started without the detector.

#include <php.h>
#include <Zend/zend_exceptions.h>

#include "race_notes.h"
#include "race_change.h"
#include "_cgo_export.h"
#include "own.h"

// A line of code and the one that called its function.
typedef struct {
	str_slot file, caller;
	uint32_t line, caller_line;
} spot;

// A property of the app's that is watched. Its clock counts what tasks did to
// it: a change in place, and an assignment of a whole value, also of the one
// that was there.
struct cairo_race_place {
	uint64_t id;           // never another place's, also once an object is gone and the next has its memory
	const zend_property_info *info;
	bool object;           // an object's, not a class's
	bool told;             // reported, or not one to watch: nothing more is noted
	uint64_t clock;
	uint64_t changed_at;   // the clock when its value last became another
	spot changed;
	struct {
		int64_t request;   // 0: none, or a task of no request
		uint64_t clock;
		uint64_t mark;     // of the value (mark_of())
		bool owned;        // the request did not make the value of what it read
		spot at;
	} last;                // the last assignment
};
typedef cairo_race_place place;
typedef cairo_race_use use;

// What a task knows of a property; or, under no task, what its request last
// assigned to it.
typedef struct {
	uint64_t of;       // the place's id
	uint64_t task;
	uint64_t clock;    // the property's, up to which the task knows its value
	uint64_t mark;     // of the value that the task read, or that the request assigned
	bool read;         // the task has read a value that is not its own
	bool wrote;        // and has assigned one since
	bool nothing;      // the property held no value when it was read
	bool owned;        // as in place.last
	bool grown;        // the request has changed its value in place since
	spot at;
} entry;

// What is noted for one request: it goes with the request.
typedef struct {
	int64_t request;
	uint64_t task;        // the first of its tasks that used something
	bool several;         // and another one did
	bool forgot;          // it had more entries than it may have
	HashTable *entries;   // key_of() => entry
} memory;

#define ENTRIES_MAX 4096   // of a request: with that many it starts anew

// All of it is the memory of the thread's PHP request.
REQUEST_PTR(HashTable *, places);     // the address of a property => its place
REQUEST_PTR(HashTable *, memories);   // the address of a memory => the memory, which this table owns
REQUEST_PTR(memory *, mine);          // the running request's: the core moves it at a switch (race_keeps)
REQUEST_FLAG(closed);                 // the PHP request shuts down: nothing is noted from here on
REQUEST_FLAG(worlds_told);

static zend_ulong at(const void *thing)
{
	return (zend_ulong)(uintptr_t)thing;
}

static void spot_drop(spot *s)
{
	str_drop(&s->file);
	str_drop(&s->caller);
}

static void spot_set(spot *s, const zend_execute_data *ex)
{
	str_share(&s->file, ex->func->op_array.filename);
	s->line = ex->opline->lineno;
	const zend_execute_data *by = ex->prev_execute_data;
	while (by != NULL && (by->func == NULL || !ZEND_USER_CODE(by->func->type))) {
		by = by->prev_execute_data;
	}
	if (by == NULL) {
		str_drop(&s->caller);
		return;
	}
	str_share(&s->caller, by->func->op_array.filename);
	s->caller_line = by->opline->lineno;
}

// ---- what is noted ----------------------------------------------------------

static void place_free(zval *v)
{
	place *p = Z_PTR_P(v);
	spot_drop(&p->changed);
	spot_drop(&p->last.at);
	mem_drop(p);
}

static void entry_free(zval *v)
{
	entry *e = Z_PTR_P(v);
	spot_drop(&e->at);
	mem_drop(e);
}

static void memory_free(zval *v)
{
	memory *m = Z_PTR_P(v);
	cairo_race_objects_left(m->request);
	table_drop(&m->entries);
	mem_drop(m);
}

// Whether file is one of Cairo's own.
bool cairo_race_in_runtime(zend_string *file)
{
	const char *dir = cairo_runtime_files_dir();
	size_t len = strlen(dir);
	return ZSTR_LEN(file) > len && ZSTR_VAL(file)[len] == '/' && memcmp(ZSTR_VAL(file), dir, len) == 0;
}

// Whether the property is one to say nothing of: Cairo's own, PHP's, one that
// each request has for itself, one that is set once.
static bool of_nobody(const zval *slot, const zend_property_info *info, bool object)
{
	const zend_class_entry *ce = info->ce;
	return ce->type != ZEND_USER_CLASS || cairo_race_in_runtime(ce->info.user.filename)
		|| (object ? (info->flags & ZEND_ACC_READONLY) != 0 : !cairo_static_is_shared(slot));
}

void cairo_race_at(use *u, const zval *slot, const zend_property_info *info, bool object)
{
	static __thread uint64_t ids;
	if (places == NULL) {
		table_new(&places, 64, place_free);
	}
	u->slot = slot;
	ZVAL_DEREF(u->slot);
	u->p = zend_hash_index_find_ptr(places, at(slot));
	if (u->p != NULL) {
		return;
	}
	OWN_MEM(place, made);
	mem_new_zeroed(made, 1);
	mem_at(made, 0).id = ++ids;
	mem_at(made, 0).info = info;
	mem_at(made, 0).object = object;
	mem_at(made, 0).told = of_nobody(slot, info, object);
	u->p = zend_hash_index_add_new_ptr(places, at(slot), mem_give(made));
}

bool cairo_race_follows(const use *u)
{
	return !u->p->told;
}

const zend_property_info *cairo_race_info(const use *u)
{
	return u->p->info;
}

void cairo_race_forget_slot(const zval *slot)
{
	if (places != NULL) {
		zend_hash_index_del(places, at(slot));
	}
}

static void memory_drop(memory *m)
{
	zend_hash_index_del(memories, at(m));
}

// The running request's memory, made when it has none.
static memory *memory_for(int64_t request)
{
	if (mine != NULL && mine->request != request) {
		memory_drop(mine);
		mine = NULL;
	}
	if (mine == NULL) {
		if (memories == NULL) {
			table_new(&memories, 8, memory_free);
		}
		OWN_MEM(memory, made);
		mem_new_zeroed(made, 1);
		mem_at(made, 0).request = request;
		memory *m = mem_give(made);
		zend_hash_index_add_new_ptr(memories, at(m), m);
		mine = m;
	}
	if (mine->entries == NULL) {
		table_new(&mine->entries, 8, entry_free);
	}
	return mine;
}

bool cairo_race_alone(const use *u)
{
	memory *m = memory_for(u->request);
	if (m->task == 0) {
		m->task = u->task;
	} else if (m->task != u->task) {
		m->several = true;
	}
	return !m->several;
}

static zend_ulong key_of(const place *p, uint64_t task)
{
	return (zend_ulong)cairo_race_mixed(p->id, task);
}

// What task noted of p, or for task 0 its request; NULL when nothing.
static entry *entry_of(const use *u, uint64_t task)
{
	if (mine == NULL || mine->request != u->request || mine->entries == NULL) {
		return NULL;
	}
	entry *e = zend_hash_index_find_ptr(mine->entries, key_of(u->p, task));
	return e != NULL && e->of == u->p->id && e->task == task ? e : NULL;
}

// The same, made when missing.
static entry *entry_for(const use *u, uint64_t task)
{
	entry *e = entry_of(u, task);
	if (e != NULL) {
		return e;
	}
	memory *m = memory_for(u->request);
	if (zend_hash_num_elements(m->entries) >= ENTRIES_MAX) {
		zend_hash_clean(m->entries);
		m->forgot = true;
	}
	OWN_MEM(entry, made);
	mem_new_zeroed(made, 1);
	mem_at(made, 0).of = u->p->id;
	mem_at(made, 0).task = task;
	return zend_hash_index_update_ptr(m->entries, key_of(u->p, task), mem_give(made));
}

// ---- the report -------------------------------------------------------------

static cairo_race_spot seen_from_go(spot *s)
{
	cairo_race_spot out = {ZSTR_VAL(str_of(&s->file)), NULL, s->line, s->caller_line};
	if (str_of(&s->caller) != NULL && !cairo_race_in_runtime(str_of(&s->caller))) {
		out.caller = ZSTR_VAL(str_of(&s->caller));
	}
	return out;
}

static void tell(const use *u, int kind, entry *first, spot *between)
{
	place *p = u->p;
	p->told = true;
	if (of_nobody(u->slot, p->info, p->object)) {
		return;  // registered since it was first used
	}
	spot here = {0};
	spot_set(&here, u->ex);
	bool anonymous = p->info->ce->ce_flags & ZEND_ACC_ANON_CLASS;
	cairo_race_found found = {
		.cls = ZSTR_VAL(p->info->ce->name),
		.cls_file = anonymous ? ZSTR_VAL(p->info->ce->info.user.filename) : NULL,
		.cls_line = p->info->ce->info.user.line_start,
		.property = zend_get_unmangled_property_name(p->info->name),
		.kind = kind,
		.object = p->object,
		.nothing = first->nothing,
		.first = seen_from_go(&first->at),
		.between = seen_from_go(between),
		.last = seen_from_go(&here),
	};
	goRaceFound(&found);
	spot_drop(&here);
}

// ---- the rules --------------------------------------------------------------

// Whether the request that uses p gave it a value of its own and another
// request has given it another one since.
static bool is_anothers(const use *u, const entry *own, bool changes)
{
	const place *p = u->p;
	if (own == NULL || !own->owned || p->last.request == 0 || p->last.request == u->request || p->last.clock <= own->clock) {
		return false;
	}
	if (own->mark != 0 && p->last.mark != 0 && own->mark != p->last.mark) {
		return true;
	}
	// Both began with the same value, an empty list for what each collects:
	// it is one list for the two once either adds to it.
	return p->last.owned && (own->grown || changes || p->changed_at > p->last.clock);
}

void cairo_race_read(const use *u)
{
	place *p = u->p;
	if (u->request == 0) {
		return;
	}
	// Most properties of a service are assigned by nobody: one lookup less.
	entry *own = p->last.request == 0 ? NULL : entry_of(u, 0);
	if (is_anothers(u, own, false)) {
		tell(u, CAIRO_RACE_FOREIGN, own, &p->last.at);
		return;
	}
	entry *seen = entry_of(u, u->task);
	if (seen != NULL && seen->wrote && seen->clock >= p->changed_at) {
		return;   // the task's own value, which says nothing of the others'
	}
	seen = entry_for(u, u->task);
	seen->read = true;
	seen->wrote = false;
	seen->clock = p->clock;
	seen->mark = cairo_race_quick_mark(u->slot);
	seen->nothing = Z_TYPE_P(u->slot) <= IS_NULL;
	spot_set(&seen->at, u->ex);
}

// A change that starts from the value that is there, in one step.
void cairo_race_changed(const use *u)
{
	place *p = u->p;
	entry *own = entry_of(u, 0), *seen = entry_of(u, u->task);
	if (is_anothers(u, own, true)) {
		tell(u, CAIRO_RACE_FOREIGN, own, &p->last.at);
		return;
	}
	bool current = seen != NULL && seen->clock >= p->changed_at;
	p->changed_at = ++p->clock;
	spot_set(&p->changed, u->ex);
	if (current) {
		seen->clock = p->clock;
	}
	if (own != NULL && p->last.clock <= own->clock) {
		own->grown = true;
	}
}

// Whether the task that assigns the value with that mark does so over another
// task's change, with a value of before it. was is the mark of the value that
// is there now.
static bool is_stale(const use *u, const entry *seen, uint64_t mark, uint64_t was)
{
	if (seen == NULL || !seen->read || seen->clock >= u->p->changed_at) {
		return false;
	}
	if (seen->wrote && (mark == 0 || mark != seen->mark)) {
		return false;
	}
	if (seen->mark != 0 && seen->mark == was) {
		return false;   // what it had read is there again
	}
	// Or the other put there what it assigns now. Two numbers that are the
	// same are no excuse: both counted from the same one.
	bool number = Z_TYPE_P(u->slot) == IS_LONG || Z_TYPE_P(u->slot) == IS_DOUBLE;
	return mark == 0 || mark != was || (number && !seen->nothing);
}

// An assignment of a whole value, whose mark is mark, over one whose mark is
// was.
void cairo_race_assigned(const use *u, uint64_t mark, uint64_t was)
{
	place *p = u->p;
	entry *own = entry_of(u, 0), *seen = entry_of(u, u->task);
	if (is_stale(u, seen, mark, was)) {
		tell(u, CAIRO_RACE_STALE, seen, &p->changed);
		return;
	}
	bool owned = seen == NULL || !seen->read ? mine == NULL || !mine->forgot
		: own != NULL && own->owned && p->last.clock <= own->clock;
	bool as_read = seen != NULL && !seen->wrote && seen->clock >= p->changed_at;
	p->clock++;
	if (mark == 0 || mark != was) {
		p->changed_at = p->clock;
		spot_set(&p->changed, u->ex);
	}
	p->last.request = u->request;
	p->last.clock = p->clock;
	p->last.mark = mark;
	p->last.owned = owned;
	spot_set(&p->last.at, u->ex);
	if (u->request == 0) {
		return;
	}
	seen = entry_for(u, u->task);
	seen->wrote = true;
	seen->clock = p->clock;
	if (as_read) {
		seen->mark = was;   // also of an array, which no read looks through
	}
	own = entry_for(u, 0);
	own->clock = p->clock;
	own->mark = mark;
	own->owned = owned;
	own->grown = false;
	spot_set(&own->at, u->ex);
}

// ---- the opcodes ------------------------------------------------------------

// A constant operand of op, as RT_CONSTANT() finds it, which takes the const
// off.
const zval *cairo_race_constant(const zend_op *op, znode_op operand)
{
	return (const zval *)((const char *)op + (int32_t)operand.constant);
}

// The class that an opcode names, without loading one; NULL when that cannot
// be told.
static zend_class_entry *class_of(zend_execute_data *execute_data, const zend_op *op)
{
	if (op->op2_type == IS_CONST) {
		const zval *name = cairo_race_constant(op, op->op2);
		return zend_lookup_class_ex(Z_STR_P(name), Z_STR_P(name + 1), ZEND_FETCH_CLASS_NO_AUTOLOAD);
	}
	if (op->op2_type != IS_UNUSED) {
		return Z_CE_P(EX_VAR(op->op2.var));
	}
	zend_class_entry *scope = EX(func)->common.scope;
	switch (op->op2.num & ZEND_FETCH_CLASS_MASK) {
		case ZEND_FETCH_CLASS_SELF: return scope;
		case ZEND_FETCH_CLASS_PARENT: return scope != NULL ? scope->parent : NULL;
		case ZEND_FETCH_CLASS_STATIC: return Z_TYPE(EX(This)) == IS_OBJECT ? Z_OBJCE(EX(This)) : Z_CE(EX(This));
		default: return NULL;
	}
}

// Whether the constants that the class's declaration names have their values.
// A class in opcache is the same memory for every thread, and what a thread
// made of it is beside it.
static bool is_evaluated(const zend_class_entry *ce)
{
	if (ce->ce_flags & ZEND_ACC_CONSTANTS_UPDATED) {
		return true;
	}
	if (ce->type != ZEND_USER_CLASS || !(ce->ce_flags & ZEND_ACC_IMMUTABLE) || ZEND_MAP_PTR(ce->mutable_data) == NULL) {
		return false;
	}
	const zend_class_mutable_data *own = ZEND_MAP_PTR_GET_IMM(ce->mutable_data);
	return own != NULL && (own->ce_flags & ZEND_ACC_CONSTANTS_UPDATED);
}

// The property that the opcode is about to use, and its declaration, with
// nothing loaded, called or thrown; NULL when that cannot be told. The
// opcode's handler keeps what it found in the function's cache, where the
// class, the property and its declaration follow one another.
static zval *slot_of(zend_execute_data *execute_data, const zend_op *op, uint32_t cache, const zend_property_info **info)
{
	if (op->op1_type == IS_CONST && op->op2_type == IS_CONST && CACHED_PTR(cache + sizeof(void *)) != NULL) {
		*info = CACHED_PTR(cache + sizeof(void *) * 2);
		return CACHED_PTR(cache + sizeof(void *));
	}
	const zval *name = op->op1_type == IS_CONST ? cairo_race_constant(op, op->op1) : EX_VAR(op->op1.var);
	ZVAL_DEREF(name);
	zend_class_entry *ce = Z_TYPE_P(name) == IS_STRING ? class_of(execute_data, op) : NULL;
	// A class whose declaration names constants is evaluated by its first use,
	// which can load code: that one use of a thread is not followed.
	if (ce == NULL || !is_evaluated(ce)) {
		return NULL;
	}
	const zend_property_info *found = zend_hash_find_ptr(&ce->properties_info, Z_STR_P(name));
	if (found == NULL || !(found->flags & ZEND_ACC_STATIC)) {
		return NULL;
	}
	// Any other class gets its statics at the first use, a copy of what is
	// declared: this is one, and PHP's handler finds them there.
	if (CE_STATIC_MEMBERS(ce) == NULL) {
		zend_class_init_statics(ce);
	}
	zval *slot = CE_STATIC_MEMBERS(ce) + found->offset;
	ZVAL_DEINDIRECT(slot);
	*info = found;
	return slot;
}

bool cairo_race_begins(const zend_execute_data *ex, use *u)
{
	u->ex = ex;
	u->task = cairo_running_task(&u->request);
	if (u->task == 0 || closed) {
		return false;
	}
	if (cairo_worlds_on()) {
		if (!worlds_told) {
			worlds_told = true;
			goRaceWorlds();
		}
		return false;
	}
	return true;
}

// Whether the opcode's use of a static is one to follow: u is then filled.
static bool follows(zend_execute_data *ex, uint32_t cache, use *u)
{
	const zend_property_info *info = NULL;
	const zval *slot = cairo_race_begins(ex, u) ? slot_of(ex, ex->opline, cache, &info) : NULL;
	if (slot == NULL || info == NULL) {
		return false;
	}
	cairo_race_at(u, slot, info, false);
	return cairo_race_follows(u);
}

static user_opcode_handler_t earlier[256];   // what another extension had there, set at module startup

int cairo_race_go_on(zend_execute_data *ex)
{
	user_opcode_handler_t other = earlier[ex->opline->opcode];
	return other != NULL ? other(ex) : ZEND_USER_OPCODE_DISPATCH;
}

static int on_read(zend_execute_data *ex)
{
	const zend_op *op = ex->opline;
	uint32_t cache = op->extended_value & ~(op->opcode == ZEND_ISSET_ISEMPTY_STATIC_PROP ? ZEND_ISEMPTY : ZEND_FETCH_OBJ_FLAGS);
	use u;
	if (follows(ex, cache, &u)) {
		// An argument that the function takes by reference is its to change.
		if (op->opcode == ZEND_FETCH_STATIC_PROP_FUNC_ARG && (ZEND_CALL_INFO(ex->call) & ZEND_CALL_SEND_ARG_BY_REF)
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
	bool fetch = op->opcode == ZEND_FETCH_STATIC_PROP_W || op->opcode == ZEND_FETCH_STATIC_PROP_RW
		|| op->opcode == ZEND_FETCH_STATIC_PROP_UNSET;
	uint32_t cache = op->opcode == ZEND_ASSIGN_STATIC_PROP_OP ? (op + 1)->extended_value
		: fetch ? op->extended_value & ~ZEND_FETCH_OBJ_FLAGS : op->extended_value;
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
	bool by_reference = op->opcode == ZEND_ASSIGN_STATIC_PROP_REF;
	use u;
	if (follows(execute_data, by_reference ? op->extended_value & ~ZEND_RETURNS_FUNCTION : op->extended_value, &u)) {
		const zval *value = data->op1_type == IS_CONST ? cairo_race_constant(data, data->op1) : EX_VAR(data->op1.var);
		if (by_reference || !cairo_race_refused(execute_data, u.p->info, value)) {
			cairo_race_assigned(&u, by_reference ? 0 : cairo_race_assigned_mark(u.p->info, value), cairo_race_mark(u.slot));
		}
	}
	return cairo_race_go_on(execute_data);
}

void cairo_race_handle(const uint8_t *opcodes, size_t count, user_opcode_handler_t handler)
{
	for (size_t i = 0; i < count; i++) {
		earlier[opcodes[i]] = zend_get_user_opcode_handler(opcodes[i]);
		zend_set_user_opcode_handler(opcodes[i], handler);
	}
}

static void race_startup(void)
{
	cairo_race_change_startup();
	static const uint8_t reads[] = {ZEND_FETCH_STATIC_PROP_R, ZEND_FETCH_STATIC_PROP_IS,
		ZEND_FETCH_STATIC_PROP_FUNC_ARG, ZEND_ISSET_ISEMPTY_STATIC_PROP};
	static const uint8_t changes[] = {ZEND_FETCH_STATIC_PROP_W, ZEND_FETCH_STATIC_PROP_RW,
		ZEND_FETCH_STATIC_PROP_UNSET, ZEND_ASSIGN_STATIC_PROP_OP, ZEND_PRE_INC_STATIC_PROP,
		ZEND_PRE_DEC_STATIC_PROP, ZEND_POST_INC_STATIC_PROP, ZEND_POST_DEC_STATIC_PROP};
	static const uint8_t assigns[] = {ZEND_ASSIGN_STATIC_PROP, ZEND_ASSIGN_STATIC_PROP_REF};
	cairo_race_handle(reads, sizeof(reads), on_read);
	cairo_race_handle(changes, sizeof(changes), on_change);
	cairo_race_handle(assigns, sizeof(assigns), on_assign);
	cairo_race_objects_startup();
}

// ---- a request's memory, and the end of the PHP request ---------------------

static bool mine_empty(void)
{
	return mine == NULL;
}

static void *mine_take(void)
{
	memory *m = mine;
	mine = NULL;
	return m;
}

static void mine_give(void *state)
{
	if (mine != NULL) {
		memory_drop(mine);
	}
	mine = state;
}

static void mine_drop(void *state)
{
	memory_drop(state);
}

static const cairo_request_keeps race_keeps = {mine_empty, mine_take, mine_give, mine_drop};

static void race_request_shutdown(void)
{
	closed = true;
	mine = NULL;
	cairo_race_objects_shutdown();
	if (CG(unclean_shutdown)) {
		// PHP drops the memory as it is.
		request_forget(memories);
		request_forget(places);
		return;
	}
	table_drop(&memories);
	table_drop(&places);
}

const cairo_extension cairo_race = {
	.startup = race_startup,
	.request_shutdown = race_request_shutdown,
	.request_keeps = &race_keeps,
};
