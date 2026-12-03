#ifndef CAIRO_INTERRUPT_THROW_H
#define CAIRO_INTERRUPT_THROW_H

// An exception that was thrown while the thread's interrupt ran, before the
// opcode that was next (interrupt_throw.c). Called at the end of the
// interrupt when an exception is on its way.
void cairo_thrown_at_interrupt(void);

#endif
