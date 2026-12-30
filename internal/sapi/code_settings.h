#ifndef CAIRO_CODE_SETTINGS_H
#define CAIRO_CODE_SETTINGS_H

#include <php.h>

#include "own.h"

// The settings that a script changed (code_settings.c).
typedef struct {
	zend_ini_entry *entry;
	zend_string *value;   // NULL: the one PHP started with
} cairo_code_setting;

typedef LIST(cairo_code_setting) cairo_code_setting_list;

typedef struct {
	cairo_code_setting_list own;       // the script's, while another runs
	cairo_code_setting_list thread;    // the thread's, while the script runs
	char *zone;                        // date_default_timezone_set()
	zend_string *locale;               // setlocale()'s, as PHP keeps it for the character type
	bool locale_changed;
} cairo_code_settings;

// A script begins with what the thread has.
void cairo_code_settings_begin(cairo_code_settings *s);
// The script runs from now on: PHP gets its settings.
void cairo_code_settings_give(cairo_code_settings *s);
// And from now on it does not: PHP gets the thread's back.
void cairo_code_settings_take(cairo_code_settings *s);
// The script is over, and its settings are not in place.
void cairo_code_settings_end(cairo_code_settings *s);

#endif
