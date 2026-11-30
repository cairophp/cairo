#ifndef CAIRO_PENDING_H
#define CAIRO_PENDING_H

#include <php.h>
#include <zend_exceptions.h>

// PHP runs no function while an exception is pending. C code that calls
// PHP with one on its way (an extension that gives its connection up, an
// object that goes while its function unwinds) keeps it meanwhile, as PHP
// does for a destructor: on its own stack, because other fibers run until
// the call returns.
typedef struct {
	zend_object *thrown;
	const zend_op *before;
} cairo_pending;

static inline cairo_pending cairo_pending_aside(void)
{
	cairo_pending p = {EG(exception), EG(opline_before_exception)};
	EG(exception) = NULL;
	return p;
}

// What was thrown meanwhile comes first, with the one kept as its previous.
static inline void cairo_pending_back(cairo_pending p)
{
	if (p.thrown == NULL) {
		return;
	}
	EG(opline_before_exception) = p.before;
	if (EG(exception) != NULL) {
		zend_exception_set_previous(EG(exception), p.thrown);
	} else {
		EG(exception) = p.thrown;
	}
}

#endif
