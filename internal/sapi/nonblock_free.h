#ifndef CAIRO_NONBLOCK_FREE_H
#define CAIRO_NONBLOCK_FREE_H

#include <stdbool.h>

#include <php.h>

// The waits of an object of a listed extension that goes (nonblock_free.c):
// its free handler runs from wherever the last reference went, so no
// function of the extension is running, and the wait would be nobody's.

// Puts the binary in front of the free handlers of extension m's classes,
// for entry. NB_BY_DRIVER: m is PDO, of which a driver was listed, and an
// object of its classes is under the entry of its connection's driver.
// Under nonblock.c's lock, once or again.
#define NB_BY_DRIVER (-1)
void nb_free_mark(const zend_module_entry *m, int entry);

// A class that was linked before the class it extends was marked (an
// app's, or another extension's): it makes its objects as that class did
// then.
void nb_free_copy(zend_class_entry *ce);

// The flags of the entry whose object the running fiber frees, or 0.
int nb_freeing(void);

void nb_free_startup(void);   // once, before any PHP thread exists
void nb_free_stacks_freed(void);   // as a PHP request shuts down, and once it has ended

// From nonblock.c: the entry of the driver of a PDO object's connection on
// this thread (-1: not listed here, or no PDO object), and the gate of an
// entry that takes turns or has a limit, where nb_gated() says it has one.
// nb_enter() is false with an exception thrown (the context ended at the
// gate) or with none (the fibers inside are calling PHP back): the caller
// goes on past the gate, where its waits block the thread.
int nb_pdo_entry(zend_object *obj);
bool nb_gated(int entry);
bool nb_enter(int entry);
void nb_leave(int entry);

#endif
