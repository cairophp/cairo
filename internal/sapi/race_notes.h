#ifndef CAIRO_RACE_NOTES_H
#define CAIRO_RACE_NOTES_H

// What the files of the race detector have in common: race.c has the notes,
// the rules and the static properties, race_objects.c the properties of
// objects and race_mark.c the values. <php.h> comes before it.

#include "race.h"

// A property that is watched (race.c).
typedef struct cairo_race_place cairo_race_place;

// One use of a property by a task.
typedef struct {
	const zend_execute_data *ex;
	const zval *slot;   // with no reference on the way
	cairo_race_place *p;
	int64_t request;
	uint64_t task;
} cairo_race_use;

// ---- race.c

// The use of a property that the code in ex is about to make: whose it is.
// False when it is nobody's or nothing is watched.
bool cairo_race_begins(const zend_execute_data *ex, cairo_race_use *u);
// The place of the property in slot, made at its first use; of an object's
// when object is true. Whether its use is one to follow is u's to say.
void cairo_race_at(cairo_race_use *u, const zval *slot, const zend_property_info *info, bool object);
bool cairo_race_follows(const cairo_race_use *u);
const zend_property_info *cairo_race_info(const cairo_race_use *u);
// The place of a slot whose object is gone.
void cairo_race_forget_slot(const zval *slot);
// Whether the request of u has had one task so far, the one of u.
bool cairo_race_alone(const cairo_race_use *u);
bool cairo_race_in_runtime(zend_string *file);

// What the task does with the property: it reads it, changes the value that
// is there in one step, or assigns a whole value (whose mark is mark, and
// same when that value is there already).
void cairo_race_read(const cairo_race_use *u);
void cairo_race_changed(const cairo_race_use *u);
void cairo_race_assigned(const cairo_race_use *u, uint64_t mark, bool same);

const zval *cairo_race_constant(const zend_op *op, znode_op operand);
void cairo_race_handle(const uint8_t *opcodes, size_t count, user_opcode_handler_t handler);
int cairo_race_go_on(zend_execute_data *ex);

// ---- race_objects.c

void cairo_race_objects_startup(void);
// The notes of a request go: what it had for itself is nobody's now.
void cairo_race_objects_left(int64_t request);
void cairo_race_objects_shutdown(void);

// ---- race_mark.c

uint64_t cairo_race_mixed(uint64_t mark, uint64_t more);
uint64_t cairo_race_mark(const zval *v);
// For each read: no array is looked through.
uint64_t cairo_race_quick_mark(const zval *v);
// The mark that v has once it is in the property: PHP converts one that is
// of another type than the property's ("5" for an int).
uint64_t cairo_race_assigned_mark(const zend_property_info *info, const zval *v);

#endif
