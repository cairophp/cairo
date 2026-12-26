// opcache and the time of a file, for a reload. See opcache_times.h.

#include <php.h>

#include "extension.h"
#include "opcache_times.h"

// A reload started the thread. This outlives its PHP requests.
static __thread bool reloaded;

#if PHP_VERSION_ID >= 80400
// The thread's own value of the setting (ZTS gives each thread a copy of the
// table): what php.ini set, until the thread ends.
static void set_for_thread(const char *name, const char *value)
{
	zend_ini_entry *entry = zend_hash_str_find_ptr(EG(ini_directives), name, strlen(name));
	if (entry == NULL) {
		return;
	}
	zend_string *v = zend_string_init(value, strlen(value), 1);
	if (entry->on_modify != NULL
		&& entry->on_modify(entry, v, entry->mh_arg1, entry->mh_arg2, entry->mh_arg3, ZEND_INI_STAGE_STARTUP) != SUCCESS) {
		zend_string_release_ex(v, 1);
		return;
	}
	if (entry->value != NULL) {
		zend_string_release(entry->value);
	}
	entry->value = v;
}
#endif

void cairo_opcache_thread(void)
{
#if PHP_VERSION_ID >= 80400
	zend_ini_entry *validates = zend_hash_str_find_ptr(EG(ini_directives), ZEND_STRL("opcache.validate_timestamps"));
	if (validates == NULL || validates->value == NULL || zend_ini_parse_bool(validates->value)) {
		return;   // no opcache, or it compares with the disk already
	}
	set_for_thread("opcache.revalidate_freq", "315360000");
	set_for_thread("opcache.validate_timestamps", "1");
#endif
}

// The code has changed since the server started, and the calling thread was
// started after: for the PHP request that runs, opcache compares each file
// it has with the one on disk, whatever php.ini says, or the thread would
// run the old code. Before PHP 8.4, where nothing tells that opcache is
// about to wipe its cache under the threads that run (startgate.h), the
// request compiles for itself instead. PHP puts the settings back as the
// request ends.
static void look_at_the_disk(void)
{
#if PHP_VERSION_ID >= 80400
	static const char *const ini[][2] = {{"opcache.validate_timestamps", "1"}, {"opcache.revalidate_freq", "0"}};
#else
	static const char *const ini[][2] = {{"opcache.enable", "0"}};
#endif
	for (size_t i = 0; i < sizeof(ini) / sizeof(ini[0]); i++) {
		zend_string *name = zend_string_init(ini[i][0], strlen(ini[i][0]), 0);
		zend_alter_ini_entry_chars(name, ini[i][1], strlen(ini[i][1]), PHP_INI_USER, PHP_INI_STAGE_RUNTIME);
		zend_string_release(name);
	}
}

PHP_FUNCTION(cairo_see_new_code)
{
	ZEND_PARSE_PARAMETERS_NONE();
	if (!cairo_loop_reached()) {
		reloaded = true;
	}
	cairo_opcache_request();
}

void cairo_opcache_request(void)
{
	if (reloaded) {
		look_at_the_disk();
	}
}
