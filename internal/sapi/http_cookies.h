#ifndef CAIRO_HTTP_COOKIES_H
#define CAIRO_HTTP_COOKIES_H

#include "extension.h"

// cairo_cookies(): a Cookie header as PHP's $_COOKIE has it, for the
// requests whose superglobals Cairo's PHP builds (Superglobals::build()).
extern const cairo_extension cairo_http_cookies;

#endif
