// See autoload.h.

#include <php.h>
#include <zend_execute.h>
#include <zend_fibers.h>

#include "autoload.h"
#include "fibers.h"
#include "parked.h"
#include "under.h"
#include "own.h"

#define SLEEP 0   // Waits::SLEEP (waits.php)

static zend_class_entry *(*load)(zend_string *name, zend_string *lc_name);   // PHP's

// The classes that are being loaded, each with the fiber that does
// (cairo_fiber_owner()): compared, never followed.
REQUEST_PTR(HashTable *, loading);

static const zend_fiber_context *loader_of(zend_string *lc_name)
{
	return loading != NULL ? zend_hash_find_ptr(loading, lc_name) : NULL;
}

bool cairo_autoloading(void)
{
	if (loading == NULL || zend_hash_num_elements(loading) == 0) {
		return false;
	}
	const zend_fiber_context *own = cairo_fiber_owner(), *by;
	EACH_PTR(loading, by) {
		if (by == own) {
			return true;
		}
	}
	return false;
}

// Waits until the other fiber is through with the class. Whether the running
// fiber goes on to load it itself: false for one that cannot wait, which PHP
// tells that there is no such class, and for one whose context ended.
static bool wait_for(zend_string *lc_name)
{
	for (int64_t ms = 1; loader_of(lc_name) != NULL; ms = ms < 16 ? ms * 2 : 16) {
		cairo_under u;
		if (EG(exception) != NULL || EG(active_fiber) == NULL || zend_fiber_switch_blocked()
			|| cairo_under_of(cairo_fiber_current(), &u) != CAIRO_UNDER_PARK) {
			return false;
		}
		cairo_park_fiber(cairo_under_wait_id(), u.context, u.request, MIN(u.until, cairo_under_now() + ms * 1000000), SLEEP, NULL);
		if (EG(exception) != NULL || cairo_under_ended(&u)) {
			return false;
		}
	}
	return true;
}

static zend_class_entry *autoload(zend_string *name, zend_string *lc_name)
{
	// PHP has the class in its own list: every other fiber comes here too.
#if PHP_VERSION_ID >= 80600
	zend_hash_del(&EG(autoload_current_classnames), lc_name);
#else
	zend_hash_del(EG(in_autoload), lc_name);
#endif
	zend_fiber_context *own = cairo_fiber_owner();
	const zend_fiber_context *by = loader_of(lc_name);
	if (by == own) {
		return NULL;   // the autoloader asks for its own class
	}
	if (by != NULL) {
		if (!wait_for(lc_name)) {
			return NULL;
		}
		zend_class_entry *there = zend_lookup_class_ex(name, lc_name, ZEND_FETCH_CLASS_NO_AUTOLOAD);
		if (there != NULL) {
			return there;
		}
	}
	if (loading == NULL) {
		table_new(&loading, 8, NULL);
	}
	zend_hash_update_ptr(loading, lc_name, own);
	zend_class_entry *ce = load(name, lc_name);
	zend_hash_del(loading, lc_name);
	return ce;
}

void cairo_autoload_startup(void)
{
	if (zend_autoload != NULL) {
		load = zend_autoload;
		zend_autoload = autoload;
	}
}

void cairo_autoload_shutdown(void)
{
	if (!CG(unclean_shutdown) && loading != NULL) {
		table_drop(&loading);
	}
}
