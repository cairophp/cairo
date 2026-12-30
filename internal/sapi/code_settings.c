// The settings of each script, where scripts run side by side in fiber mode
// (code_state.c): ini_set() and what calls it (error_reporting(),
// set_include_path(), ignore_user_abort()), the time zone and the locale.
//
// PHP keeps a setting once for the thread and takes back what a script
// changed as its PHP request ends. Here a script's changes are taken back
// whenever another request's fiber runs, and made again when the script goes
// on. Which settings a script changed is PHP's own list to tell, compared
// with what the thread had when the script came in, so nothing is asked of
// the functions that change one. They hold the script's own strings, its
// literals among them, which are freed with its code: no setting of the
// thread's may lead to one after that.
//
// A setting that is each request's own already moves by itself and is left
// alone here (cairo_local_ini()), and so are the session's, which are back to
// the thread's by the time a script's code leaves (fiber_session.c).
#include <php.h>
#include <locale.h>
#include <zend_ini.h>
#include <zend_operators.h>
#include <ext/date/php_date.h>
#include <ext/standard/basic_functions.h>

#include "code_settings.h"
#include "fiber_local.h"
#include "switch_guard.h"
#include "own.h"

REQUEST_PTR(zend_date_globals *, date);

static void note(cairo_code_setting_list *list, zend_ini_entry *entry, zend_string *value)
{
	list_push(list, ((cairo_code_setting){.entry = entry}));
	if (value != NULL) {
		str_share(&list_at(list, list_count(list) - 1).value, value);
	}
}

static void clear(cairo_code_setting_list *list)
{
	for (uint32_t i = 0; i < list_count(list); i++) {
		str_drop(&list_at(list, i).value);
	}
	list_cut(list, 0);
}

static zend_string *value_in(cairo_code_setting_list *list, const zend_ini_entry *entry)
{
	for (uint32_t i = 0; i < list_count(list); i++) {
		if (list_at(list, i).entry == entry) {
			return list_at(list, i).value;
		}
	}
	return NULL;
}

// Whether the setting has the value (NULL: the one PHP started with).
static bool has(const zend_ini_entry *entry, const zend_string *value)
{
	if (value == NULL || !entry->modified || entry->value == NULL) {
		return value == NULL && !entry->modified;
	}
	return entry->value == value || zend_string_equals(entry->value, value);
}

// As the thread's PHP request starts and ends, not as a script asks: a
// script can only narrow some settings (open_basedir), and what it narrowed
// is widened again for the others.
static void set(zend_ini_entry *entry, zend_string *value)
{
	if (has(entry, value)) {
		return;
	}
	if (value == NULL
		|| zend_alter_ini_entry_ex(entry->name, value, ZEND_INI_USER, ZEND_INI_STAGE_ACTIVATE, true) != SUCCESS) {
		zend_restore_ini_entry(entry->name, ZEND_INI_STAGE_DEACTIVATE);
	}
}

static void set_all(cairo_code_setting_list *list)
{
	for (uint32_t i = 0; i < list_count(list); i++) {
		set(list_at(list, i).entry, list_at(list, i).value);
	}
}

static void come_in(void *arg)
{
	cairo_code_settings *s = arg;
	zend_ini_entry *entry;
	if (EG(modified_ini_directives) != NULL) {
		EACH_PTR(EG(modified_ini_directives), entry) {
			if (entry->modified && !cairo_local_ini_is(entry)) {
				note(&s->thread, entry, entry->value);
			}
		}
	}
	set_all(&s->own);
}

static void go_out(void *arg)
{
	cairo_code_settings *s = arg;
	clear(&s->own);
	zend_ini_entry *entry;
	if (EG(modified_ini_directives) != NULL) {
		EACH_PTR(EG(modified_ini_directives), entry) {
			if (entry->modified && !cairo_local_ini_is(entry) && !has(entry, value_in(&s->thread, entry))) {
				note(&s->own, entry, entry->value);
			}
		}
	}
	for (uint32_t i = 0; i < list_count(&s->thread); i++) {
		if (!list_at(&s->thread, i).entry->modified) {   // the script restored it
			note(&s->own, list_at(&s->thread, i).entry, NULL);
		}
	}
	for (uint32_t i = 0; i < list_count(&s->own); i++) {
		set(list_at(&s->own, i).entry, value_in(&s->thread, list_at(&s->own, i).entry));
	}
	clear(&s->thread);
}

static bool none_changed(void)
{
	return EG(modified_ini_directives) == NULL || zend_hash_num_elements(EG(modified_ini_directives)) == 0;
}

static void exchange(cairo_code_settings *s)
{
	if (date != NULL) {
		char *zone = date->timezone;
		date->timezone = s->zone;
		s->zone = zone;
	}
	zend_string *locale = BG(ctype_string);
	BG(ctype_string) = s->locale;
	s->locale = locale;
	bool changed = BG(locale_changed);
	BG(locale_changed) = s->locale_changed;
	s->locale_changed = changed;
}

// PHP keeps EG(error_reporting) for each fiber, with what an @ around a wait
// made of it, and reads it here after this has run: it stays what it is.
void cairo_code_settings_give(cairo_code_settings *s)
{
	exchange(s);
	if (none_changed() && list_count(&s->own) == 0) {
		return;
	}
	int reporting = EG(error_reporting);
	cairo_switch_guarded(come_in, s);
	EG(error_reporting) = reporting;
}

void cairo_code_settings_take(cairo_code_settings *s)
{
	exchange(s);
	if (none_changed() && list_count(&s->thread) == 0) {
		clear(&s->own);
		return;
	}
	int reporting = EG(error_reporting);
	cairo_switch_guarded(go_out, s);
	EG(error_reporting) = reporting;
}

void cairo_code_settings_begin(cairo_code_settings *s)
{
	if (date == NULL) {
		const zend_module_entry *module = zend_hash_str_find_ptr(&module_registry, ZEND_STRL("date"));
		date = module != NULL && module->globals_id_ptr != NULL ? TSRMG_BULK(*module->globals_id_ptr, zend_date_globals *) : NULL;
	}
	*s = (cairo_code_settings){.locale_changed = false};
	if (date != NULL && date->timezone != NULL) {
		OWN_MEM(char, zone);
		size_t size = strlen(date->timezone) + 1;
		mem_new(zone, size);
		mem_write(zone, 0, date->timezone, size);
		s->zone = mem_give(zone);
	}
}

// The locale is the process's, as in every PHP with threads: a script that
// changed it has it put back as PHP does when a request ends.
void cairo_code_settings_end(cairo_code_settings *s)
{
	cairo_local_ini_settle();   // the settings that move by themselves are not in the lists here
	clear(&s->own);
	clear(&s->thread);
	list_drop(&s->own);
	list_drop(&s->thread);
	mem_drop(s->zone);
	str_drop(&s->locale);
	if (s->locale_changed) {
		setlocale(LC_ALL, "C");
		zend_reset_lc_ctype_locale();
		zend_update_current_locale();
	}
}
