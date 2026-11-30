#ifndef CAIRO_NONBLOCK_FREE_H
#define CAIRO_NONBLOCK_FREE_H

#include <stdbool.h>

#include <php.h>

// The waits of an object of a listed extension that goes (nonblock_free.c):
// its free handler runs from wherever the last reference went, so no
// function of the extension is running, and the wait would be nobody's.

// Puts the binary in front of the free handlers of extension m's classes,
// for entry. Under nonblock.c's lock, once or again.
void nb_free_mark(const zend_module_entry *m, int entry);

// A class of an app that was linked before the class it extends was
// marked: it makes its objects as that class did then.
void nb_free_copy(zend_class_entry *ce);

// The flags of the entry whose object the running fiber frees, or 0.
int nb_freeing(void);

void nb_free_startup(void);   // once, before any PHP thread exists
void nb_free_request_end(void);

// From nonblock.c: an entry's flags on this thread (0: not listed here),
// and the gate of one that takes turns. nb_enter() is false with an
// exception thrown: the context ended at the gate.
int nb_flags_of(int entry);
bool nb_enter(int entry);
void nb_leave(int entry);

#endif
