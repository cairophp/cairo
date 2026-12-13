// A stand-in for phpredis, for a test that runs where phpredis is not
// installed: an extension named `redis`, as phpredis is, whose client keeps
// its connection in a PHP stream, as phpredis does, sends a line and reads
// the line that answers it. Cairo knows an extension by its name, so what
// it does for a loaded phpredis with no line of the app it does for this.
// A read that fails gives the connection up and closes the stream.
// nonblocking_redis_test.go builds it and loads it into the server it tests.

#include <php.h>
#include <zend_exceptions.h>

typedef struct {
	zval stream;   // the connection, a stream resource; undefined before connect
	zend_object std;
} client;

static zend_object_handlers client_handlers;

static client *client_of(zend_object *obj)
{
	return (client *)((char *)obj - offsetof(client, std));
}

static zend_object *client_new(zend_class_entry *ce)
{
	client *c = zend_object_alloc(sizeof(*c), ce);
	ZVAL_UNDEF(&c->stream);
	zend_object_std_init(&c->std, ce);
	object_properties_init(&c->std, ce);
	c->std.handlers = &client_handlers;
	return &c->std;
}

static void client_free(zend_object *obj)
{
	zval_ptr_dtor(&client_of(obj)->stream);
	zend_object_std_dtor(obj);
}

// RedisStandIn::__construct(string $address)
// Connects to $address ("127.0.0.1:6379"), within 5 s.
PHP_METHOD(RedisStandIn, __construct)
{
	zend_string *address;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_STR(address)
	ZEND_PARSE_PARAMETERS_END();
	client *c = client_of(Z_OBJ_P(ZEND_THIS));
	if (!Z_ISUNDEF(c->stream)) {
		zend_throw_exception(NULL, "RedisStandIn: connected already", 0);
		RETURN_THROWS();
	}
	zend_string *url = zend_strpprintf(0, "tcp://%s", ZSTR_VAL(address));
	struct timeval tv = {5, 0};
	php_stream *stream = php_stream_xport_create(ZSTR_VAL(url), ZSTR_LEN(url), 0,
		STREAM_XPORT_CLIENT | STREAM_XPORT_CONNECT, NULL, &tv, NULL, NULL, NULL);
	zend_string_release(url);
	if (stream == NULL) {
		if (!EG(exception)) {
			zend_throw_exception(NULL, "RedisStandIn: no connection", 0);
		}
		RETURN_THROWS();
	}
	php_stream_to_zval(stream, &c->stream);
}

// RedisStandIn::ask(string $line): string|false
// Sends $line and returns the line that answers it, without its end;
// false when the connection is gone or the read failed.
PHP_METHOD(RedisStandIn, ask)
{
	zend_string *line;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_STR(line)
	ZEND_PARSE_PARAMETERS_END();
	client *c = client_of(Z_OBJ_P(ZEND_THIS));
	php_stream *stream = NULL;
	if (Z_TYPE(c->stream) == IS_RESOURCE) {
		php_stream_from_zval_no_verify(stream, &c->stream);
	}
	if (stream == NULL) {
		RETURN_FALSE;
	}
	size_t len;
	char *reply = NULL;
	if (php_stream_write(stream, ZSTR_VAL(line), ZSTR_LEN(line)) == (ssize_t)ZSTR_LEN(line)
			&& php_stream_write(stream, "\n", 1) == 1) {
		reply = php_stream_get_line(stream, NULL, 0, &len);
	}
	if (reply == NULL) {
		zend_list_close(Z_RES(c->stream));
		RETURN_FALSE;
	}
	while (len > 0 && (reply[len - 1] == '\n' || reply[len - 1] == '\r')) {
		len--;
	}
	RETVAL_STRINGL(reply, len);
	efree(reply);
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_client_construct, 0, 0, 1)
	ZEND_ARG_TYPE_INFO(0, address, IS_STRING, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_MASK_EX(arginfo_client_ask, 0, 1, MAY_BE_STRING | MAY_BE_FALSE)
	ZEND_ARG_TYPE_INFO(0, line, IS_STRING, 0)
ZEND_END_ARG_INFO()

static const zend_function_entry client_methods[] = {
	PHP_ME(RedisStandIn, __construct, arginfo_client_construct, ZEND_ACC_PUBLIC)
	PHP_ME(RedisStandIn, ask, arginfo_client_ask, ZEND_ACC_PUBLIC)
	PHP_FE_END
};

static PHP_MINIT_FUNCTION(redis)
{
	zend_class_entry ce;
	INIT_CLASS_ENTRY(ce, "RedisStandIn", client_methods);
	zend_register_internal_class(&ce)->create_object = client_new;
	memcpy(&client_handlers, &std_object_handlers, sizeof(client_handlers));
	client_handlers.offset = offsetof(client, std);
	client_handlers.free_obj = client_free;
	client_handlers.clone_obj = NULL;
	return SUCCESS;
}

zend_module_entry redis_module_entry = {
	STANDARD_MODULE_HEADER,
	"redis",
	NULL,
	PHP_MINIT(redis), NULL, NULL, NULL, NULL,
	"1",
	STANDARD_MODULE_PROPERTIES
};

ZEND_GET_MODULE(redis)
