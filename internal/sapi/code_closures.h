// The closures that PHP keeps, for a request that runs a script (code_state.c).
#ifndef CAIRO_CODE_CLOSURES_H
#define CAIRO_CODE_CLOSURES_H

#include <php.h>
#include <zend_stack.h>

typedef struct {
#if PHP_VERSION_ID >= 80600
	HashTable converted;   // strlen(...)
	HashTable partial;     // str_replace('a', 'b', ?)
	zend_stack lambdas;    // fn () => 1
#else
	char none;
#endif
} cairo_code_closures;

// Exchanges the closures with those that PHP has.
void cairo_code_closures_exchange(cairo_code_closures *c);

// Makes them those that a script starts with. The thread's own are in place.
void cairo_code_closures_begin(cairo_code_closures *c);

// The script's are in place and its functions go next: lets go of them. What
// Cairo's own functions keep goes to the thread, whose closures c has.
void cairo_code_closures_end(cairo_code_closures *c);

// The thread's own are in place: lets go of those that Cairo's functions kept,
// which have empty caches now.
void cairo_code_closures_forget(void);

#endif
