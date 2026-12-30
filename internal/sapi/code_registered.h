// What a script registers with PHP or leaves with it, for a request that runs
// one (code_state.c).
#ifndef CAIRO_CODE_REGISTERED_H
#define CAIRO_CODE_REGISTERED_H

#include <php.h>
#include <php_streams.h>
#include <zend_llist.h>

typedef struct {
	HashTable *wrappers;       // stream_wrapper_register()
	HashTable *filters;        // stream_filter_register()
	HashTable *filter_classes;
	php_stream_context *context;   // stream_context_get_default(); its resource has the count
	zend_llist *ticks;         // register_tick_function()
	zend_llist tickers;        // what PHP calls at a tick: the one that goes through ticks
	zend_string *tokens;       // strtok()
	char *next_token;          // in tokens
	size_t tokens_len;
} cairo_code_registered;

// At module startup, before a thread copies the function table.
void cairo_code_registered_startup(void);

// Exchanges what is registered with what PHP has.
void cairo_code_registered_exchange(cairo_code_registered *r);

// Makes it that of a script that starts: nothing, but for PHP's own.
void cairo_code_registered_begin(cairo_code_registered *r);

// The script's is in place: lets go of what holds values of it.
void cairo_code_registered_drop_values(void);

// The script's is in place and its classes go next: lets go of the rest.
void cairo_code_registered_end(void);

// The script's literals go next: what PHP keeps that can be one of them is
// let go of, or gets a text of its own.
void cairo_code_registered_forget_strings(void);

#endif
