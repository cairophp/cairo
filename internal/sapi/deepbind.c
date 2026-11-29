// An extension that PHP loads from a shared library must find the calls
// this binary defines (nonblock_calls.c, libpq_wait.c) the way a built-in
// one does. PHP before 8.5 loads every extension with RTLD_DEEPBIND, which
// has the library look in its own dependencies first: its poll(), read()
// and fcntl() were libc's, and the app's list never saw them. PHP 8.5 no
// longer asks for it. The binary defines dlopen() and takes the flag out,
// for whoever asks: a library bound that way waits past every hook here.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <dlfcn.h>
#include <pthread.h>
#include <stddef.h>

#ifdef RTLD_DEEPBIND   // glibc's alone

static void *(*libc_dlopen)(const char *, int);
static pthread_once_t found = PTHREAD_ONCE_INIT;

static void find_dlopen(void)
{
	libc_dlopen = (void *(*)(const char *, int))dlsym(RTLD_NEXT, "dlopen");
}

void *dlopen(const char *file, int mode)
{
	pthread_once(&found, find_dlopen);
	if (libc_dlopen == NULL) {
		return NULL;
	}
	return libc_dlopen(file, mode & ~RTLD_DEEPBIND);
}

#endif
