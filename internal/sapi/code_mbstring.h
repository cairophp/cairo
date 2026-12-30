// What ext/mbstring keeps for a request: the encodings, the order of
// detection and what an mb_ereg function left, for a request that runs a
// script (code_state.c).
//
// The handlers of its ini settings write some of this too, so the change of
// one request's settings for another's stands between cairo_code_mbstring_out()
// and cairo_code_mbstring_in().
#ifndef CAIRO_CODE_MBSTRING_H
#define CAIRO_CODE_MBSTRING_H

#include <php.h>

#ifdef HAVE_MBSTRING
#include <ext/mbstring/mbstring.h>

#define CAIRO_MBSTRING_FIELDS(X) \
	X(const mbfl_encoding *, current_internal_encoding) \
	X(const mbfl_encoding *, current_http_output_encoding) \
	X(const mbfl_encoding *, http_input_identify) \
	X(const mbfl_encoding *, http_input_identify_get) \
	X(const mbfl_encoding *, http_input_identify_post) \
	X(const mbfl_encoding *, http_input_identify_cookie) \
	X(const mbfl_encoding *, http_input_identify_string) \
	X(const mbfl_encoding **, current_detect_order_list) \
	X(size_t, current_detect_order_list_size) \
	X(HashTable *, all_encodings_list) \
	X(int, current_filter_illegal_mode) \
	X(uint32_t, current_filter_illegal_substchar) \
	X(size_t, illegalchars) \
	X(bool, outconv_enabled) \
	X(unsigned int, outconv_state) \
	X(zend_string *, last_used_encoding_name) \
	X(const mbfl_encoding *, last_used_encoding) \
	X(bool, internal_encoding_set) \
	X(bool, http_output_set) \
	X(bool, http_input_set)
#else
#define CAIRO_MBSTRING_FIELDS(X)
#endif

typedef struct {
#define CAIRO_MBSTRING_FIELD(type, field) type field;
	CAIRO_MBSTRING_FIELDS(CAIRO_MBSTRING_FIELD)
#undef CAIRO_MBSTRING_FIELD
	void *regex;   // PHP's own struct for mb_ereg(), or NULL
} cairo_code_mbstring;

// At module startup.
void cairo_code_mbstring_startup(void);

// The thread's is in place: makes that of a script that starts with it.
void cairo_code_mbstring_begin(cairo_code_mbstring *m);

// Takes what is in place away, to m or, with NULL, as the thread's own.
void cairo_code_mbstring_out(cairo_code_mbstring *m);

// Puts m in place, or with NULL the thread's own.
void cairo_code_mbstring_in(const cairo_code_mbstring *m);

// The script's is in place: ends it as PHP ends a request's.
void cairo_code_mbstring_end(void);

// The PHP request shuts down with the thread's in place: ends a script's.
void cairo_code_mbstring_cut(const cairo_code_mbstring *m);
void cairo_code_mbstring_shutdown(void);

#endif
