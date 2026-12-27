// How Cairo's C code finds the PHP globals of the thread it runs on.
//
// EG(), CG(), SG() and their kin read a field of the thread's own copy of
// PHP's globals. Without ZEND_ENABLE_STATIC_TSRMLS_CACHE each one is a call
// of tsrm_get_ls_cache(), which asks pthread_getspecific(): a fifth of the
// instructions of a fiber switch (cairophp/benchmarks, IMPROVEMENTS.md, step
// 72). With it they read a thread-local pointer, as PHP's own code does.
//
// Where PHP is linked into the binary (scripts/build-static.sh), that
// pointer is PHP's own (_tsrm_ls_cache), which PHP sets for every thread
// that gets its globals. Where PHP is a library of its own (the Makefile,
// the native image), libphp.so keeps its pointer to itself, so the binary
// has one of its own, as an extension that PHP loads has
// (ZEND_COMPILE_DL_EXT), and sets it wherever a thread gets its globals.
//
// A thread that gave its globals back has the pointer cleared: PHP clears
// only what tsrm_get_ls_cache() reads. Code that can run on a thread with no
// PHP (the libc functions the binary defines) asks tsrm_get_ls_cache()
// before it reads a global, and is right either way.
#include <php.h>
#include <TSRM.h>

#include "tsrm_cache.h"
#include "own.h"

#if defined(ZTS) && defined(ZEND_ENABLE_STATIC_TSRMLS_CACHE)

#ifdef ZEND_COMPILE_DL_EXT
ZEND_TSRMLS_CACHE_DEFINE()
#endif

void cairo_tsrm_cache_set(void)
{
	ZEND_TSRMLS_CACHE_UPDATE();
}

void cairo_tsrm_cache_forget(void)
{
	ZEND_TSRMLS_CACHE = NULL;
}

#else

void cairo_tsrm_cache_set(void)
{
}

void cairo_tsrm_cache_forget(void)
{
}

#endif
