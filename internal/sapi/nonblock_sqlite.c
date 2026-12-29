// Whether SQLite's waits may suspend a fiber.
//
// SQLite waits for another connection's lock inside sqlite3_step(), in a
// sleep, and holds the mutex of its connection meanwhile. That one is no
// other fiber's to ask for: a gate for each connection keeps them out
// (nonblock_each.c). Connections that share a cache (cache=shared in a
// file: name, SQLITE_OPEN_SHAREDCACHE, an ATTACH of either) have a second
// mutex in common, which is held through the sleep too: another fiber of the
// thread that came to it would wait for a fiber that cannot run, for good.
//
// No name or flag that PHP sees tells of every such connection. SQLite
// itself does: opening one asks for the mutex SQLITE_MUTEX_STATIC_OPEN,
// which nothing else uses. So SQLite gets its own mutexes back with one
// function in front that looks out for that (SQLITE_CONFIG_MUTEX, which is
// for such wrappers), and from the first shared cache of the process on,
// all of SQLite's waits hold their thread, as they do under PHP.

#include <php.h>
#include <dlfcn.h>

#include "nonblock_sqlite.h"
#include "own.h"

// SQLite's interface, by hand: a build need not have its header.
typedef struct sqlite3_mutex sqlite3_mutex;
typedef struct {
	int (*init)(void);
	int (*end)(void);
	sqlite3_mutex *(*alloc)(int type);
	void (*free)(sqlite3_mutex *);
	void (*enter)(sqlite3_mutex *);
	int (*try)(sqlite3_mutex *);
	void (*leave)(sqlite3_mutex *);
	int (*held)(sqlite3_mutex *);
	int (*notheld)(sqlite3_mutex *);
} sqlite3_mutex_methods;

#define SQLITE_CONFIG_MUTEX 10
#define SQLITE_CONFIG_GETMUTEX 11
#define SQLITE_MUTEX_STATIC_OPEN 4

// Where SQLite is linked in, or a library of the binary's own (PHP's).
extern int sqlite3_config(int, ...) __attribute__((weak));
extern int sqlite3_initialize(void) __attribute__((weak));
extern int sqlite3_shutdown(void) __attribute__((weak));

static sqlite3_mutex *(*alloc)(int type);   // SQLite's own; written once, before PHP has a second thread
static bool shares = true;                  // atomic: until SQLite is known to tell, and once it told

static sqlite3_mutex *watch_alloc(int type)
{
	if (type == SQLITE_MUTEX_STATIC_OPEN) {
		__atomic_store_n(&shares, true, __ATOMIC_RELAXED);
	}
	return alloc(type);
}

bool nb_sqlite_shares(void)
{
	return __atomic_load_n(&shares, __ATOMIC_RELAXED);
}

// Only before anybody has used SQLite: it refuses a setting afterwards, and
// its waits stay as they were then.
void nb_sqlite_startup(void)
{
	int (*config)(int, ...) = sqlite3_config;
	int (*initialize)(void) = sqlite3_initialize;
	int (*shutdown)(void) = sqlite3_shutdown;
	if (config == NULL) {
		config = (int (*)(int, ...))dlsym(RTLD_DEFAULT, "sqlite3_config");
		initialize = (int (*)(void))dlsym(RTLD_DEFAULT, "sqlite3_initialize");
		shutdown = (int (*)(void))dlsym(RTLD_DEFAULT, "sqlite3_shutdown");
	}
	sqlite3_mutex_methods own = {0};
	if (config == NULL || initialize == NULL || shutdown == NULL || config(SQLITE_CONFIG_GETMUTEX, &own) != 0) {
		return;
	}
	// SQLite chooses its mutexes the first time it starts.
	if (own.alloc == NULL
		&& (initialize() != 0 || shutdown() != 0 || config(SQLITE_CONFIG_GETMUTEX, &own) != 0 || own.alloc == NULL)) {
		return;
	}
	alloc = own.alloc;
	own.alloc = watch_alloc;
	if (config(SQLITE_CONFIG_MUTEX, &own) == 0) {
		__atomic_store_n(&shares, false, __ATOMIC_RELAXED);
	}
}
