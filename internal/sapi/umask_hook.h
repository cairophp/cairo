#ifndef CAIRO_UMASK_HOOK_H
#define CAIRO_UMASK_HOOK_H

#include <sys/types.h>
#include <php.h>

// The umask of the process, read and not set.
mode_t cairo_umask_now(void);

// PHP's umask(), which reads the umask without setting another.
ZEND_NAMED_FUNCTION(cairo_hook_umask);

#endif
