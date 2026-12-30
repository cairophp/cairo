#ifndef CAIRO_CODE_TABLES_H
#define CAIRO_CODE_TABLES_H

#include <php.h>

#include "own.h"

// Whether a file is one of Cairo's own PHP files.
bool cairo_is_own_file(const zend_string *file);

typedef struct {
	zend_op_array *code;
	void *cache;
} cairo_code_cache;

// PHP's tables of functions, classes and constants, and where it keeps what
// belongs to one of them and changes (its map of pointers: statics, caches),
// as a set that can be exchanged for another (code_state.c).
typedef struct {
	HashTable *functions, *classes, *constants;
	HashTable strings;         // the literals of code that opcache does not have
	void *map_real, *map_base;
	size_t map_size, map_last;
	LIBC_MEM(char) caches;     // of the functions that the thread has
	LIBC_MEM(cairo_code_cache) direct;   // those that a function has itself, which opcache does not have
	uint32_t own_functions, own_classes, own_constants;      // the thread's, which come first
	uint32_t from_functions, from_classes, from_constants;   // how long the thread's tables were for this copy
} cairo_code_tables;

// Exchanges the set with the one that PHP has.
void cairo_code_tables_exchange(cairo_code_tables *t);

// Makes the set one that a script starts with: the thread's own code, as if
// none of it was called yet. The thread's own set is in
// place. False when there is no memory.
bool cairo_code_tables_begin(cairo_code_tables *t);

// With the set in place: lets go of the values that the script's functions
// and classes keep, whose destructors are the app's code.
void cairo_code_tables_drop_values(const cairo_code_tables *t);

// With the set in place: takes what the script declared out again. False
// when objects of classes that go with it still live: then they stay, and
// the set is not for another request. *gone: classes that
// opcache does not have went.
bool cairo_code_tables_cut(const cairo_code_tables *t, bool *gone);

// With the thread's own set in place again: Cairo's functions forget what they
// remember of classes, by their address, that are gone: the next class there
// can be another. PHP looks up again what a cache lacks.
void cairo_code_tables_forget_classes(void);

// With the thread's own set in place again, once nothing leads to the script's
// code any more: its literals go.
void cairo_code_tables_forget_strings(cairo_code_tables *t);

// The set is for nobody any more: its memory goes.
void cairo_code_tables_end(cairo_code_tables *t);

// The thread's PHP request ends, and every set of its has.
void cairo_code_tables_shutdown(void);

#endif
