// The thread's own pointer to its PHP globals. See tsrm_cache.c.
#ifndef CAIRO_TSRM_CACHE_H
#define CAIRO_TSRM_CACHE_H

// The calling thread has its PHP globals now (php_tsrm_startup(),
// ts_resource(0)).
void cairo_tsrm_cache_set(void);

// The calling thread gave them back (ts_free_thread(), tsrm_shutdown()).
void cairo_tsrm_cache_forget(void);

#endif
