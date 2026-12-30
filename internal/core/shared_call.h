#ifndef CAIRO_SHARED_CALL_H
#define CAIRO_SHARED_CALL_H

#include <php.h>

// The calls of Cairo\Sync\Atomic, Cairo\Sync\Map and a Cairo\Channel by a
// name (php/shared.php) into Go, where what the threads share by a name
// lives (shared_atomic.go, shared_map.go, shared_channel.go). The logic is
// Go's; this is the way there, with nothing built that the call does not
// need: an atomic's integers cross as they are, and a map's key and values
// and a channel's value as internal/wire's bytes of each, with no PHP array
// around them and no name of an operation to look up. Through an operation
// (Go::callNow) a counter's add was 420 ns and a map's load 725.

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_atomic, 0, 0, 2)
	ZEND_ARG_INFO(0, what)
	ZEND_ARG_INFO(0, id)
	ZEND_ARG_INFO(0, a)
	ZEND_ARG_INFO(0, b)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_shared, 0, 0, 2)
	ZEND_ARG_INFO(0, what)
	ZEND_ARG_INFO(0, id)
	ZEND_ARG_INFO(0, key)
	ZEND_ARG_INFO(0, a)
	ZEND_ARG_INFO(0, b)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_kept, 0, 0, 1)
	ZEND_ARG_INFO(0, text)
ZEND_END_ARG_INFO()

PHP_FUNCTION(cairo_kept);
PHP_FUNCTION(cairo_atomic);
PHP_FUNCTION(cairo_shared);

#endif
