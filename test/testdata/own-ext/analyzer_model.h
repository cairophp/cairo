// For GCC's analyzer only (test/own_analyzer_test.go): PHP's allocator as
// libc's, whose rules the analyzer knows. PHP's own hides a block's life
// behind functions that the analyzer cannot see into.
#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <stdlib.h>

// PHP's own inline functions (a string's release) have to be read with the
// names below, so zend_alloc.h is read here by itself, before PHP's other
// headers. Up to PHP 8.3 it includes zend.h, and with it those functions:
// zend.h is held back for this one include.
#include <zend_types.h>
#define ZEND_H
#include <zend_alloc.h>
#undef ZEND_H
#undef emalloc
#undef safe_emalloc
#undef efree
#undef efree_size
#undef ecalloc
#undef erealloc
#undef erealloc2
#undef safe_erealloc
#undef estrdup
#undef estrndup
#undef pemalloc
#undef safe_pemalloc
#undef pefree
#undef pefree_size
#undef pecalloc
#undef perealloc
#undef perealloc2
#undef safe_perealloc
#undef pestrdup

// PHP's allocator returns no NULL: out of memory is a fatal error there.
static inline void *model_made(void *memory)
{
	if (memory == NULL) {
		abort();
	}
	return memory;
}
#define emalloc(size) model_made(__builtin_malloc(size))
#define safe_emalloc(n, s, o) model_made(__builtin_malloc((n) * (s) + (o)))
#define efree(p) free(p)
#define efree_size(p, s) free(p)
#define ecalloc(n, s) model_made(__builtin_calloc(n, s))
#define erealloc(p, s) model_made(__builtin_realloc(p, s))
#define erealloc2(p, s, c) model_made(__builtin_realloc(p, s))
#define safe_erealloc(p, n, s, o) model_made(__builtin_realloc(p, (n) * (s) + (o)))
#define estrdup(s) model_made(__builtin_strdup(s))
#define estrndup(s, n) model_made(__builtin_strndup(s, n))
#define pemalloc(size, persistent) model_made(__builtin_malloc(size))
#define safe_pemalloc(n, s, o, persistent) model_made(__builtin_malloc((n) * (s) + (o)))
#define pefree(p, persistent) free(p)
#define pefree_size(p, s, persistent) free(p)
#define pecalloc(n, s, persistent) model_made(__builtin_calloc(n, s))
#define perealloc(p, s, persistent) model_made(__builtin_realloc(p, s))
#define perealloc2(p, s, c, persistent) model_made(__builtin_realloc(p, s))
#define safe_perealloc(p, n, s, o, persistent) model_made(__builtin_realloc(p, (n) * (s) + (o)))
#define pestrdup(s, persistent) model_made(__builtin_strdup(s))
