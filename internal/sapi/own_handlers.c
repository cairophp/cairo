// See own_handlers.h.

#include <string.h>

#include <php.h>
#include <zend_stack.h>

#include "extension.h"
#include "own_handlers.h"
#include "own.h"

static __thread bool based;       // the three below are noted
static __thread int base_count;   // how many of PHP's stack are the thread's
static __thread int base_levels;
REQUEST_VALS(base, 1);            // the thread's handler, or none

static bool same(const zval *a, const zval *b)
{
	return Z_TYPE_P(a) == Z_TYPE_P(b) && (Z_TYPE_P(a) == IS_UNDEF || Z_COUNTED_P(a) == Z_COUNTED_P(b));
}

static int own_count(void)
{
	return EG(user_error_handlers).top - base_count + 1;   // and the one in force
}

void cairo_own_handlers_stay(void)
{
	base_count = EG(user_error_handlers).top;
	base_levels = EG(user_error_handler_error_reporting);
	val_drop(&base[0]);
	val_share(&base[0], &EG(user_error_handler));
	based = true;
}

bool cairo_own_handlers_empty(void)
{
	if (UNEXPECTED(!based)) {
		cairo_own_handlers_stay();
	}
	if (EXPECTED(EG(user_error_handlers).top == base_count && same(&EG(user_error_handler), &base[0]))) {
		return true;
	}
	return own_count() < 1;   // it took the thread's away, which is its to do
}

// The request's are gone from PHP's stack, and the thread's own is in force.
static void back_to_base(void)
{
	EG(user_error_handlers).top = EG(user_error_handlers_error_reporting).top = base_count;
	val_share(&EG(user_error_handler), &base[0]);
	EG(user_error_handler_error_reporting) = base_levels;
}

void cairo_own_handlers_lose(void)
{
	if (cairo_own_handlers_empty()) {
		return;
	}
	zend_stack *all = &EG(user_error_handlers), *of_all = &EG(user_error_handlers_error_reporting);
	val_drop(&EG(user_error_handler));
	while (all->top > base_count) {
		OWN_VAL(gone);
		val_move(&gone, (zval *)zend_stack_base(all) + --all->top);
		of_all->top = all->top;
	}
	back_to_base();
}

void cairo_own_handlers_take(cairo_own_handlers *h)
{
	if (cairo_own_handlers_empty()) {
		return;
	}
	int count = own_count();
	if (!libc_mem_new(h->set, count)) {
		cairo_own_handlers_lose();
		return;
	}
	zval *stack = zend_stack_base(&EG(user_error_handlers));
	const int *levels = zend_stack_base(&EG(user_error_handlers_error_reporting));
	for (int i = 0; i < count - 1; i++) {
		cairo_own_handler *one = &libc_mem_at(h->set, i);
		val_move(&one->handler, &stack[base_count + i]);
		one->levels = levels[base_count + i];
	}
	cairo_own_handler *last = &libc_mem_at(h->set, count - 1);
	val_move(&last->handler, &EG(user_error_handler));
	last->levels = EG(user_error_handler_error_reporting);
	h->on_base = count > 1 && same(&libc_mem_at(h->set, 0).handler, &base[0]);
	back_to_base();
}

// One more handler, over the one in force. PHP's stack has the room that it
// had when these were on it; a place that it would have to grow for is not
// asked for in the middle of a switch, and the handler is let go of.
static void put(zval *handler, int levels)
{
	zend_stack *all = &EG(user_error_handlers), *of_all = &EG(user_error_handlers_error_reporting);
	if (all->top >= all->max || of_all->top >= of_all->max) {
		val_drop(handler);
		return;
	}
	zval *place = (zval *)zend_stack_base(all) + all->top++;
	ZVAL_UNDEF(place);
	val_move(place, &EG(user_error_handler));
	((int *)zend_stack_base(of_all))[of_all->top++] = EG(user_error_handler_error_reporting);
	val_move(&EG(user_error_handler), handler);
	EG(user_error_handler_error_reporting) = levels;
}

void cairo_own_handlers_give(cairo_own_handlers *h)
{
	size_t count = libc_mem_count(h->set);
	if (count == 0) {
		return;
	}
	cairo_own_handler *lowest = &libc_mem_at(h->set, 0);
	if (h->on_base) {
		val_drop(&lowest->handler);   // the thread's, which is in force
	} else {
		val_drop(&EG(user_error_handler));
		val_move(&EG(user_error_handler), &lowest->handler);
		EG(user_error_handler_error_reporting) = lowest->levels;
	}
	for (size_t i = 1; i < count; i++) {
		cairo_own_handler *one = &libc_mem_at(h->set, i);
		put(&one->handler, one->levels);
	}
	libc_mem_drop(h->set);
	cairo_giveway_note_handlers();
}

void cairo_own_handlers_drop(cairo_own_handlers *h, bool request_memory)
{
	for (size_t i = 0; request_memory && i < libc_mem_count(h->set); i++) {
		val_drop(&libc_mem_at(h->set, i).handler);
	}
	libc_mem_drop(h->set);
}

void cairo_own_handlers_shutdown(void)
{
	if (!CG(unclean_shutdown)) {
		val_drop(&base[0]);
	}
	based = false;
}

void cairo_own_handlers_request_end(void)
{
	based = false;
}
