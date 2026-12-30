// What header_register_callback() set: PHP calls it once, just before a
// page's headers are sent. PHP has one for its request, which here serves many.
#ifndef CAIRO_HEADER_CALLBACK_H
#define CAIRO_HEADER_CALLBACK_H

#include <php.h>

#include "extension.h"

#if PHP_VERSION_ID >= 80600
typedef zend_fcall_info_cache cairo_header_callback;
#else
typedef zval cairo_header_callback;
#endif

// Nothing in it, to begin with.
void cairo_header_callback_begin(cairo_header_callback *callback);

// Exchanges one with PHP's.
void cairo_header_callback_exchange(cairo_header_callback *callback);

void cairo_header_callback_drop(cairo_header_callback *callback);

// Whether the running code set one that was not called yet.
bool cairo_header_callback_is_set(void);

// Lets go of one that was never called.
void cairo_header_callback_forget(void);

extern const cairo_extension cairo_header_callbacks;

#endif
