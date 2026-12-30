#ifndef CAIRO_INTERRUPT_THROW_H
#define CAIRO_INTERRUPT_THROW_H

// An exception that was thrown while the thread's interrupt ran, before the
// opcode that was next (interrupt_throw.c). Called at the end of the
// interrupt when an exception is on its way.
void cairo_thrown_at_interrupt(void);

// The frame of ex is left before its opcode next has begun: what that code
// has in hand is let go of, and PHP has nothing left to do for the frame.
void cairo_unwind_before(zend_execute_data *ex, const zend_op *next);

// The result of ex's opcode op, which may not have begun, is not freed.
void cairo_forget_result(zend_execute_data *ex, const zend_op *op);

#endif
