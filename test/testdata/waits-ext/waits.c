// A PHP extension for the tests of App::nonBlocking(): the waits that no
// function of PHP's own makes. nonblocking_ext_test.go builds it with the C
// compiler and loads it into the server it tests.

#include <errno.h>
#include <fcntl.h>
#include <unistd.h>

#include <php.h>

// waits_record_lock(resource $stream, bool $lockf = false): int
// Takes a write lock of the process on the whole file of $stream, waiting
// for whoever holds one: with fcntl(F_SETLKW), or with lockf(). Returns 0,
// or the errno.
PHP_FUNCTION(waits_record_lock)
{
	zval *zstream;
	bool with_lockf = false;
	php_stream *stream;
	int fd;
	ZEND_PARSE_PARAMETERS_START(1, 2)
		Z_PARAM_RESOURCE(zstream)
		Z_PARAM_OPTIONAL
		Z_PARAM_BOOL(with_lockf)
	ZEND_PARSE_PARAMETERS_END();
	php_stream_from_zval(stream, zstream);
	if (php_stream_cast(stream, PHP_STREAM_AS_FD, (void **)&fd, 0) != SUCCESS) {
		RETURN_LONG(EBADF);
	}
	struct flock lock = {.l_type = F_WRLCK, .l_whence = SEEK_SET};
	int r = with_lockf ? lockf(fd, F_LOCK, 0) : fcntl(fd, F_SETLKW, &lock);
	RETURN_LONG(r == 0 ? 0 : errno);
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_waits_record_lock, 0, 1, IS_LONG, 0)
	ZEND_ARG_INFO(0, stream)
	ZEND_ARG_TYPE_INFO(0, lockf, _IS_BOOL, 0)
ZEND_END_ARG_INFO()

static const zend_function_entry waits_functions[] = {
	PHP_FE(waits_record_lock, arginfo_waits_record_lock)
	PHP_FE_END
};

zend_module_entry waits_module_entry = {
	STANDARD_MODULE_HEADER,
	"waits",
	waits_functions,
	NULL, NULL, NULL, NULL, NULL,
	"1",
	STANDARD_MODULE_PROPERTIES
};

ZEND_GET_MODULE(waits)
