#ifndef CAIRO_OPCACHE_TIMES_H
#define CAIRO_OPCACHE_TIMES_H

#include <php.h>

// opcache and the time of a file, for a reload (Engine.Reload).
//
// With opcache.validate_timestamps=0 in php.ini, opcache records no time for
// a file it compiles, and a file with none is never compared with the disk
// again: the threads that a reload starts, which turn the check on
// (runtime.php), could not tell the new code from the old and ran the old.
// Where php.ini turns the check off, a thread turns it on with a
// revalidate_freq of ten years before its first PHP request: opcache records
// the time of each file as it compiles it, which it reads anyway
// (file_update_protection), and compares it again only on a thread that a
// reload started, which turns revalidate_freq down to 0.
//
// It sets the thread's own value of both, as PHP-FPM applies a pool's
// php_admin_value: no request end puts php.ini's back, so a request pays
// nothing for it. PHP 8.4 and newer: before, a reload's threads do not use
// opcache at all (runtime.php).

// On a PHP thread (the declare phase's too), after ts_resource() and before
// its first PHP request.
void cairo_opcache_thread(void);

// cairo_see_new_code(): void
// The PHP request that runs sees the code that is on the disk now: the
// runtime's PHP calls it in each PHP request that it runs on a thread that a
// reload started (runtime.php), first before the thread comes to its loop.
// Not ini_set(), which php.ini can disable: a server that could not reload
// then could not be deployed to. On a thread that no reload started it does
// nothing once the thread has come to its loop (cairo_loop_reached()), where
// an app's code could call it: one PHP request can serve all of the thread's
// requests, and each would pay for it.
PHP_FUNCTION(cairo_see_new_code);

// The same for a PHP request that an extension serves in C (cserve.h), which
// runs no runtime: nothing on a thread that no reload started.
void cairo_opcache_request(void);

#endif
