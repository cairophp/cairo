#ifndef CAIRO_RACE_CHANGE_H
#define CAIRO_RACE_CHANGE_H

// Whether an opcode that looks like a change of a property is one
// (race_change.c, for the race detector). <php.h> comes before it.

void cairo_race_change_startup(void);

// Whether PHP is about to refuse v as the value of the property: the
// assignment throws a TypeError and leaves the property as it was.
bool cairo_race_refused(const zend_execute_data *execute_data, const zend_property_info *info, const zval *v);

// Whether the opcode hands the property to a function that takes the array by
// reference and only moves its position: end(), reset(), next(), prev().
bool cairo_race_only_moves(const zend_execute_data *ex);

#endif
