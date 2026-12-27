// A PHP extension that the tests build (test/own_test.go): each function
// uses one part of internal/core/own.h as Cairo's C does, and check.php
// compares what it returns and what it leaves behind. The functions named
// *_hand do the same with PHP's own calls, for the cost of the layer.
#include <php.h>
#include <ext/json/php_json.h>
#include <main/php_variables.h>
#include <malloc.h>
#include <pthread.h>

static void dial_sync(zval *opts, zval *return_value)
{
	ZVAL_LONG(return_value, 100 + (Z_TYPE_P(opts) == IS_ARRAY ? zend_hash_num_elements(Z_ARRVAL_P(opts)) : 0));
}

// The end of cairo_sock_dial() (internal/sapi/socket_hook.c) as it was
// before the layer: 11 frees by hand on 4 ways out.
static void dial_hand(bool is_tls, zend_string *host, double timeout, zval *group, zval *return_value)
{
	zval opts;
	ZVAL_UNDEF(&opts);
	if (is_tls) {
		ZVAL_COPY(&opts, group);
	}
	zval fname, args[4], retval;
	ZVAL_STRING(&fname, "own_t_connect");
	ZVAL_STRING(&args[0], is_tls ? "tls" : "tcp");
	ZVAL_STRINGL(&args[1], ZSTR_VAL(host), ZSTR_LEN(host));
	ZVAL_DOUBLE(&args[2], timeout);
	if (is_tls) {
		ZVAL_COPY(&args[3], &opts);
	} else {
		array_init(&args[3]);
	}
	ZVAL_UNDEF(&retval);
	int rc = call_user_function(NULL, NULL, &fname, &retval, 4, args);
	zval_ptr_dtor(&fname);
	zval_ptr_dtor(&args[0]);
	zval_ptr_dtor(&args[1]);
	zval_ptr_dtor(&args[3]);
	if (EG(exception) != NULL) {
		zval_ptr_dtor(&retval);
		zval_ptr_dtor(&opts);
		RETURN_LONG(-1);
	}
	if (rc != SUCCESS || Z_TYPE(retval) == IS_NULL || Z_TYPE(retval) == IS_UNDEF) {
		zval_ptr_dtor(&retval);
		if (is_tls) {
			dial_sync(&opts, return_value);
			zval_ptr_dtor(&opts);
			return;
		}
		RETURN_LONG(0);
	}
	zval_ptr_dtor(&opts);
	ZVAL_COPY(return_value, &retval);
	zval_ptr_dtor(&retval);
}

static zend_long sum_hand(zend_long n)
{
	zend_long *numbers = safe_emalloc(n, sizeof(zend_long), 0);
	zend_long sum = 0;
	for (zend_long i = 0; i < n; i++) {
		numbers[i] = i;
	}
	for (zend_long i = 0; i < n; i++) {
		sum += numbers[i];
	}
	efree(numbers);
	return sum;
}

// A list that grows, as parked.c and fibers.c grow theirs by hand: pushed,
// then read by index.
static zend_long push_hand(zend_long n)
{
	zend_long *numbers = NULL;
	uint32_t count = 0, cap = 0;
	for (zend_long i = 0; i < n; i++) {
		if (count == cap) {
			cap = cap == 0 ? 8 : cap * 2;
			numbers = safe_erealloc(numbers, cap, sizeof(zend_long), 0);
		}
		numbers[count++] = i;
	}
	zend_long total = 0;
	for (uint32_t i = 0; i < count; i++) {
		total += numbers[i];
	}
	if (numbers != NULL) {
		efree(numbers);
	}
	return total;
}

// A slot that the thread owns, and what a destructor found there.
ZEND_TLS zval kept;
ZEND_TLS int seen_at_destruct = -1;

// What Go does for a C caller: memory of libc's, written where it is told,
// or returned. Before the layer, where libc's own calls are still there.
static void libc_message(char **out, const char *text)
{
	*out = strdup(text);
}
static char *libc_text(const char *text)
{
	return strdup(text);
}
// What PHP does for a persistent stream: its path, in memory of the process.
static char *php_path(const char *text)
{
	return pestrdup(text, 1);
}

#include "../../../internal/core/own.h"

static void dial(bool is_tls, zend_string *host, double timeout, zval *group, zval *return_value)
{
	OWN_VAL(opts);
	if (is_tls) {
		val_share(&opts, group);
	}
	OWN_ARGS(args, 4);
	ZVAL_STRING(arg(args, 0), is_tls ? "tls" : "tcp");
	ZVAL_STRINGL(arg(args, 1), ZSTR_VAL(host), ZSTR_LEN(host));
	ZVAL_DOUBLE(arg(args, 2), timeout);
	if (is_tls) {
		val_share(arg(args, 3), &opts);
	} else {
		array_init(arg(args, 3));
	}
	OWN_VAL(retval);
	bool ok = own_call("own_t_connect", args, &retval);
	if (EG(exception) != NULL) {
		RETURN_LONG(-1);
	}
	if (!ok || Z_TYPE_P(val_of(&retval)) == IS_NULL || Z_TYPE_P(val_of(&retval)) == IS_UNDEF) {
		if (is_tls) {
			dial_sync(val_of(&opts), return_value);
			return;
		}
		RETURN_LONG(0);
	}
	val_move(return_value, &retval);
}

static zend_long sum(zend_long n)
{
	OWN_MEM(zend_long, numbers);
	mem_new(numbers, n);
	zend_long total = 0;
	for (zend_long i = 0; i < n; i++) {
		mem_at(numbers, i) = i;
	}
	for (zend_long i = 0; i < n; i++) {
		total += mem_at(numbers, i);
	}
	return total;
}

static zend_long push(zend_long n)
{
	LIST(zend_long) numbers = {0};
	for (zend_long i = 0; i < n; i++) {
		list_push(&numbers, i);
	}
	zend_long total = 0;
	for (uint32_t i = 0; i < list_count(&numbers); i++) {
		total += list_at(&numbers, i);
	}
	list_drop(&numbers);
	return total;
}

// unsafe: both hand over what strdup() made, and keep nothing of it.
FILLS_LIBC(libc_message);
MAKES_LIBC(libc_text);

// A list of the thread's in the request's memory, as the parked fibers are.
REQUEST_LIST(zend_long, numbers_kept);

REQUEST_PTR(zend_function *, connect_fn);

// Values of the thread's that hold what is in the request's memory, and what
// the thread knows of that request.
REQUEST_VALS(vals_kept, 2);
REQUEST_FLAG(vals_given);

// Text of the thread's that is built in the request's memory, as the answer
// of a script is.
REQUEST_TEXT(text_kept);

// Structs of the thread's with a list in the request's memory each, as the
// gates of the listed extensions are.
typedef struct {
	LIST(zend_long) in;
	uint16_t places;
} gate_kept;
REQUEST_STRUCTS(gate_kept, gates_kept, 3);

// A function that returns a new object with its one count, as a class's
// create_object does, or none.
static zend_object *made_object(zend_class_entry *ce)
{
	return ce != NULL ? zend_objects_new(ce) : NULL;
}
// unsafe: zend_objects_new() gives its caller the new object's one count.
MAKES_OBJ(made_object);

// A function that returns memory of the request for its caller to free, as
// PHP's compiler returns an op array, or none.
static zend_long *made_number(zend_long n)
{
	if (n < 0) {
		return NULL;
	}
	zend_long *made = emalloc(sizeof(zend_long));
	*made = n;
	return made;
}
MAKES_MEM(made_number);

ZEND_BEGIN_ARG_INFO_EX(no_args, 0, 0, 0)
ZEND_END_ARG_INFO()
ZEND_BEGIN_ARG_INFO_EX(one_or_none, 0, 0, 0)
	ZEND_ARG_INFO(0, value)
ZEND_END_ARG_INFO()
ZEND_BEGIN_ARG_INFO_EX(one_arg, 0, 0, 1)
	ZEND_ARG_INFO(0, value)
ZEND_END_ARG_INFO()
ZEND_BEGIN_ARG_INFO_EX(two_args, 0, 0, 2)
	ZEND_ARG_INFO(0, first)
	ZEND_ARG_INFO(0, second)
ZEND_END_ARG_INFO()
ZEND_BEGIN_ARG_INFO_EX(three_args, 0, 0, 3)
	ZEND_ARG_INFO(0, first)
	ZEND_ARG_INFO(0, second)
	ZEND_ARG_INFO(0, third)
ZEND_END_ARG_INFO()
ZEND_BEGIN_ARG_INFO_EX(dial_args, 0, 0, 4)
	ZEND_ARG_INFO(0, tls)
	ZEND_ARG_INFO(0, host)
	ZEND_ARG_INFO(0, timeout)
	ZEND_ARG_INFO(0, options)
ZEND_END_ARG_INFO()

#define DIAL(name, fn) \
	PHP_FUNCTION(name) \
	{ \
		bool tls; \
		zend_string *host; \
		double timeout; \
		zval *group; \
		if (zend_parse_parameters(ZEND_NUM_ARGS(), "bSda", &tls, &host, &timeout, &group) == FAILURE) { \
			RETURN_THROWS(); \
		} \
		fn(tls, host, timeout, group, return_value); \
	}
DIAL(own_t_dial, dial)
DIAL(own_t_dial_hand, dial_hand)

#define SUM(name, fn) \
	PHP_FUNCTION(name) \
	{ \
		zend_long n; \
		if (zend_parse_parameters(ZEND_NUM_ARGS(), "l", &n) == FAILURE) { \
			RETURN_THROWS(); \
		} \
		RETURN_LONG(fn(n)); \
	}
SUM(own_t_sum, sum)
SUM(own_t_sum_hand, sum_hand)
SUM(own_t_push, push)
SUM(own_t_push_hand, push_hand)

// peer_fingerprint of tls_options.c: a value that may be a literal of the
// script, which has no count, goes into an array.
PHP_FUNCTION(own_t_pin)
{
	zend_string *key;
	zval *val;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "Sz", &key, &val) == FAILURE) {
		RETURN_THROWS();
	}
	array_init(return_value);
	arr_put_shared_key(return_value, ZSTR_VAL(key), ZSTR_LEN(key), val);
}

// Every verb once: a value is shared into an owner, swapped, moved into an
// array and the array moved out; what is left behind is empty.
PHP_FUNCTION(own_t_verbs)
{
	zval *a, *b;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "zz", &a, &b) == FAILURE) {
		RETURN_THROWS();
	}
	OWN_VAL(first);
	OWN_VAL(second);
	val_share(&first, a);
	val_share(&second, b);
	val_swap(&first, &second);
	val_share(&first, &first);
	val_move(&second, &second);
	OWN_VAL(list);
	array_init(val_of(&list));
	arr_put(val_of(&list), "first", &first);
	arr_put(val_of(&list), "second", &second);
	add_assoc_bool(val_of(&list), "emptied", Z_ISUNDEF_P(val_of(&first)) && Z_ISUNDEF_P(val_of(&second)));
	val_share(&first, a);
	val_drop(&first);
	add_assoc_bool(val_of(&list), "dropped", Z_ISUNDEF_P(val_of(&first)));
	val_move(return_value, &list);
}

// The host of "tcp://host:port", as crypto_peer_host() of socket_hook.c.
PHP_FUNCTION(own_t_host)
{
	zend_string *url;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "S", &url) == FAILURE) {
		RETURN_THROWS();
	}
	OWN_STR(host);
	const char *p = ZSTR_VAL(url);
	const char *scheme = strstr(p, "://");
	if (scheme != NULL) {
		p = scheme + 3;
	}
	const char *colon = strrchr(p, ':');
	if (colon == NULL) {
		str_share(&host, url);
	} else {
		str_set(&host, p, (size_t)(colon - p));
	}
	OWN_STR(other);
	str_set_lit(&other, "replaced twice");
	str_set_lit(&other, "and dropped with the block");
	str_move(&other, &host);
	if (str_of(&host) != NULL) {
		RETURN_FALSE;
	}
	val_set_str(return_value, &other);
}

// A request as JSON with what Go answered, as cairo_tls_connect_sync().
PHP_FUNCTION(own_t_json)
{
	zval *opts;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "a", &opts) == FAILURE) {
		RETURN_THROWS();
	}
	OWN_VAL(req);
	array_init(val_of(&req));
	add_assoc_double(val_of(&req), "timeout", 1.5);
	arr_put_shared(val_of(&req), "tls", opts);
	OWN_STR(host);
	str_set_lit(&host, "db.internal");
	arr_put_str(val_of(&req), "host", &host);
	OWN_TEXT(json);
	php_json_encode(text_of(&json), val_of(&req), 0);
	smart_str_0(text_of(&json));
	OWN_LIBC(char, message);
	libc_new(message, libc_text, "returned, and dropped for the next: ");
	libc_message(libc_out(message, libc_message), "from libc: ");
	libc_message(libc_out(message, libc_message), "said twice, freed once: ");
	OWN_STR(out);
	str_new(&out, zend_string_concat2, libc_of(message), strlen(libc_of(message)), text_span(&json));
	val_set_str(return_value, &out);
}

// Memory that knows its size: every element is reached by an index that is
// checked, a range is copied in against the count, and it grows with its
// count. `past` reaches one element too far in the way it names.
PHP_FUNCTION(own_t_memory)
{
	zend_long n;
	zend_string *past;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "lS", &n, &past) == FAILURE) {
		RETURN_THROWS();
	}
	OWN_MEM(zend_long, numbers);
	mem_new_zeroed(numbers, n);
	zend_long first[2] = {7, 9};
	mem_write(numbers, 0, first, 2);
	mem_grow(numbers, 2 * n);
	for (size_t i = n; i < mem_count(numbers); i++) {
		mem_at(numbers, i) = (zend_long)i;
	}
	if (zend_string_equals_literal(past, "index")) {
		mem_at(numbers, 2 * n) = 1;
	} else if (zend_string_equals_literal(past, "negative")) {
		mem_at(numbers, -n) = 1;
	} else if (zend_string_equals_literal(past, "range")) {
		mem_write(numbers, 2 * n - 1, first, 2);
	}
	zend_long total = 0;
	for (size_t i = 0; i < mem_count(numbers); i++) {
		total += mem_of(numbers)[i];
	}
	OWN_MEM(char, text);
	mem_new(text, 32);
	snprintf(mem_span(text), "%d of %d", (int)total, (int)mem_count(numbers));
	RETURN_STRING(mem_of(text));
}

// Memory of libc that this code makes: an element with an owner, kept in a
// slot and linked into a chain, memory with a count, and a list. Nothing
// here raises PHP's error for want of memory: a word that asks libc says
// whether it got any. `past` reaches one element too far in the way it names.
LIBC_SLOT(struct chain_link, link_slot);
typedef struct chain_link {
	zend_long number;
	LIBC_MEM(char) label;
	link_slot next;
} chain_link;
static __thread link_slot chain;

// A new first link. What an element owns besides is ended by its maker.
static bool link_push(link_slot *head, zend_long number)
{
	OWN_LIBC_ONE(chain_link, made);
	if (!libc_one(made) || !libc_mem_new(libc_at(made).label, 24)) {
		return false;
	}
	char text[24];
	int len = snprintf(text, sizeof(text), "link %d", (int)number);
	libc_at(made).number = number;
	libc_mem_write(libc_at(made).label, 0, text, (size_t)len + 1);
	libc_move(libc_at(made).next, *head);
	libc_keep(*head, made);
	return true;
}

// The first link leaves, and the rest of the chain moves up.
static void link_pop(link_slot *head)
{
	if (libc_in(*head) == NULL) {
		return;
	}
	OWN_LIBC_ONE(chain_link, out);
	libc_take(out, *head);
	libc_move(*head, libc_at(out).next);
	libc_mem_drop(libc_at(out).label);
}

PHP_FUNCTION(own_t_libc)
{
	zend_long n;
	zend_string *past;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "lS", &n, &past) == FAILURE) {
		RETURN_THROWS();
	}
	bool made = true;
	for (zend_long i = 0; made && i < n; i++) {
		made = link_push(&chain, i);
	}
	OWN_LIBC_MEM(zend_long, numbers);
	made = made && libc_mem_new(numbers, n);
	LIBC_LIST(zend_long) list = {0};
	for (zend_long i = 0; made && i < n; i++) {
		made = libc_list_push(&list, i * 3);
	}
	zend_long total = 0, links = 0;
	if (made) {
		zend_long two[2] = {7, 9};
		for (size_t i = 0; i < libc_mem_count(numbers); i++) {
			libc_mem_at(numbers, i) = (zend_long)i;
		}
		if (n >= 2) {
			libc_mem_write(numbers, 0, two, 2);
		}
		if (zend_string_equals_literal(past, "index")) {
			libc_mem_at(numbers, n) = 1;
		} else if (zend_string_equals_literal(past, "negative")) {
			libc_mem_at(numbers, -n) = 1;
		} else if (zend_string_equals_literal(past, "range")) {
			libc_mem_write(numbers, n - 1, two, 2);
		} else if (zend_string_equals_literal(past, "list")) {
			libc_list_at(&list, n) = 1;
		} else if (zend_string_equals_literal(past, "take")) {
			libc_list_take(&list, n);
		} else if (zend_string_equals_literal(past, "empty")) {
			OWN_LIBC_ONE(chain_link, none);
			libc_at(none).number = n;
		} else if (zend_string_equals_literal(past, "first")) {
			total += libc_mem_first(numbers, n + 1)[0];
		}
		// Checked once for all of them, and read with no check an element.
		const zend_long *all = libc_mem_first(numbers, libc_mem_count(numbers));
		for (size_t i = 0; i < libc_mem_count(numbers); i++) {
			total += all[i];
		}
		for (const chain_link *l = libc_in(chain); l != NULL; l = libc_in(l->next)) {
			total += 100 * (l->number + (zend_long)strlen(libc_mem_of(l->label)));
			links++;
		}
		if (libc_list_count(&list) > 0) {
			libc_list_take(&list, 0);              // the last element is the first now
		}
		for (uint32_t i = 0; i < libc_list_count(&list); i++) {
			total += 10000 * libc_list_at(&list, i);
		}
	}
	link_pop(&chain);                              // one by itself, then the rest
	zend_long left = 0;
	while (libc_in(chain) != NULL) {
		link_pop(&chain);
		left++;
	}
	uint32_t listed = libc_list_count(&list);
	libc_list_drop(&list);
	libc_mem_drop(numbers);
	if (!made) {
		RETURN_FALSE;
	}
	array_init(return_value);
	add_next_index_long(return_value, total);
	add_next_index_long(return_value, links);
	add_next_index_long(return_value, left);
	add_next_index_long(return_value, listed);
	add_next_index_long(return_value, (zend_long)(libc_list_count(&list) + libc_mem_count(numbers)));
}

static unsigned int fill_ints(int *at, unsigned int count)
{
	for (unsigned int i = 0; i < count; i++) {
		at[i] = (int)i;
	}
	return count;
}

// A place that is full when it is given another element, or other memory,
// frees what it had, and a move to the place itself changes nothing.
static zend_long onto_full(void)
{
	link_slot a = {0}, b = {0};
	OWN_LIBC_ONE(chain_link, one);
	OWN_LIBC_ONE(chain_link, other);
	OWN_LIBC_MEM(int, room);
	zend_long seen = -1;
	if (libc_one(one) && libc_one(other)) {
		libc_at(one).number = 1;
		libc_at(other).number = 2;
		libc_keep(a, one);
		libc_keep(b, other);
		if (libc_one(one)) {
			libc_at(one).number = 3;
			libc_keep(a, one);                     // the link 1 is freed
			libc_move(a, b);                       // and the link 3
			libc_move(a, a);
			seen = libc_in(a)->number * 10 + (libc_in(b) == NULL);
		}
	}
	if (seen == 21 && libc_one(one) && libc_one(one)) {   // the second frees the first
		libc_take(one, a);                         // and this one the second
		seen = seen * 10 + libc_at(one).number;
		libc_keep(b, one);
		libc_drop(b);
		seen = seen * 10 + (libc_in(b) == NULL);
	}
	if (seen == 2121 && libc_mem_new(room, 4) && libc_mem_new(room, 8)) {
		seen = seen * 10 + fill_ints(libc_mem_span(room));
		seen = seen * 10 + libc_mem_at(room, 7);
	}
	libc_drop(a);
	libc_drop(b);
	return seen;
}

// Memory and built text in fields that PHP's own code would free: moved
// from one field to another, which lets go of what it had, and dropped.
PHP_FUNCTION(own_t_moves)
{
	ZEND_PARSE_PARAMETERS_NONE();
	struct { char *first, *second; smart_str built, other; } held = {0};
	OWN_MEM(char, text);
	mem_new(text, 8);
	mem_write(text, 0, "first", 6);
	held.first = mem_give(text);
	mem_new(text, 8);
	mem_write(text, 0, "second", 7);
	held.second = mem_give(text);
	mem_move(held.first, held.second);             // "first" is freed
	mem_move(held.first, held.first);
	smart_str_appends(&held.built, "built");
	smart_str_appends(&held.other, "other");
	text_move_at(&held.other, &held.built);        // "other" is let go of
	text_move_at(&held.other, &held.other);
	smart_str_0(&held.other);
	array_init(return_value);
	add_next_index_long(return_value, onto_full());
	add_next_index_string(return_value, held.first);
	add_next_index_bool(return_value, held.second == NULL && held.built.s == NULL);
	add_next_index_string(return_value, ZSTR_VAL(held.other.s));
	mem_drop(held.first);
	text_drop_at(&held.other);
	add_next_index_bool(return_value, held.first == NULL && held.other.s == NULL);
}

// How many bytes of libc's memory the process holds, where libc says
// (glibc 2.33 and newer), or -1: PHP's own count is of the request's memory.
PHP_FUNCTION(own_t_libc_held)
{
	ZEND_PARSE_PARAMETERS_NONE();
#if defined(__GLIBC__) && defined(__GLIBC_PREREQ)
#if __GLIBC_PREREQ(2, 33)
#define OWN_T_LIBC_TELLS 1
#endif
#endif
#ifdef OWN_T_LIBC_TELLS
	RETURN_LONG((zend_long)mallinfo2().uordblks);
#else
	RETURN_LONG(-1);
#endif
}

// A thread that has no PHP reaches past the end of its list: it has no
// request to end, so the process ends, and says why.
static void *off_thread(void *unused)
{
	(void)unused;
	LIBC_LIST(int) list = {0};
	volatile uint32_t at = 3;
	if (libc_list_push(&list, 1)) {
		libc_list_at(&list, at) = 2;
	}
	libc_list_drop(&list);
	return NULL;
}

PHP_FUNCTION(own_t_off_thread)
{
	ZEND_PARSE_PARAMETERS_NONE();
	pthread_t thread;
	if (pthread_create(&thread, NULL, off_thread, NULL) == 0) {
		pthread_join(thread, NULL);
	}
	RETURN_TRUE;
}

// A list that grows: pushed, read by index, an element taken from the
// middle, the last popped, cut, and its memory dropped.
PHP_FUNCTION(own_t_list)
{
	zend_long n;
	zend_string *past;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "lS", &n, &past) == FAILURE) {
		RETURN_THROWS();
	}
	LIST(zend_long) local = {0};
	for (zend_long i = 0; i < n; i++) {
		list_push(&local, i);
		list_push(&numbers_kept, i * 2);
	}
	if (zend_string_equals_literal(past, "index")) {
		list_at(&local, n) = 1;
	} else if (zend_string_equals_literal(past, "pop")) {
		list_cut(&local, 0);
		(void)list_pop(&local);
	} else if (zend_string_equals_literal(past, "cut")) {
		list_cut(&local, n + 1);
	}
	zend_long total = 0;
	for (uint32_t i = 0; i < list_count(&local); i++) {
		total += list_at(&local, i);
	}
	list_take(&local, 0);                      // the last element is the first now
	total += 1000 * list_at(&local, 0);
	total += 1000000 * list_pop(&local);
	list_cut(&local, 1);
	array_init(return_value);
	add_next_index_long(return_value, total);
	add_next_index_long(return_value, list_count(&local));
	add_next_index_long(return_value, list_count(&numbers_kept));
	list_drop(&local);
	add_next_index_long(return_value, list_count(&local));
}

PHP_FUNCTION(own_t_list_forget)
{
	ZEND_PARSE_PARAMETERS_NONE();
	list_drop(&numbers_kept);
}

// A buffer of PHP's with its size beside it, as a stream's read buffer:
// grown, written and moved inside against the size.
PHP_FUNCTION(own_t_buffer)
{
	zend_string *bytes;
	zend_long at;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "Sl", &bytes, &at) == FAILURE) {
		RETURN_THROWS();
	}
	char *buffer = NULL;
	size_t size = 0;
	buf_grow(buffer, size, 8, false);
	buf_grow(buffer, size, 2 * ZSTR_LEN(bytes) + 8, false);
	buf_grow(buffer, size, 4, false);          // never shrinks
	buf_write(buffer, size, 0, ZSTR_VAL(bytes), ZSTR_LEN(bytes));
	buf_move(buffer, size, ZSTR_LEN(bytes), 0, ZSTR_LEN(bytes));
	buf_write(buffer, size, at, "!", 1);
	RETVAL_STRINGL(buffer, 2 * ZSTR_LEN(bytes));
	mem_drop(buffer);
}

// An object and an array held by their pointer: counted in, moved between
// places and into a value.
PHP_FUNCTION(own_t_object)
{
	zval *given;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "o", &given) == FAILURE) {
		RETURN_THROWS();
	}
	zend_object *object = Z_OBJ_P(given);
	OWN_OBJ(held);
	OWN_OBJ(other);
	obj_share(&held, object);
	obj_share(&other, object);
	obj_share(&other, obj_of(&held));          // the count it had is given back
	obj_move(&other, &held);
	obj_move(&other, &other);
	zend_object *field = NULL;
	obj_move(&field, &other);
	if (obj_of(&held) != NULL || obj_of(&other) != NULL) {
		obj_drop(&field);
		RETURN_FALSE;
	}
	val_set_obj(return_value, &field);
}

// An object that a function made: the place owns its one count, lets go of
// it for the next one, and gives it to a value.
PHP_FUNCTION(own_t_object_new)
{
	bool keep;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "b", &keep) == FAILURE) {
		RETURN_THROWS();
	}
	OWN_OBJ(made);
	obj_new(&made, made_object, zend_standard_class_def);
	obj_new(&made, made_object, zend_standard_class_def);   // the first one goes
	if (!keep) {
		obj_new(&made, made_object, NULL);                  // and so does the second, for none
		RETURN_BOOL(obj_of(&made) == NULL);
	}
	val_set_obj(return_value, &made);
}

// Structs of the thread's: n numbers more in the list of each. [the count
// of the first one's list, the places of the last].
PHP_FUNCTION(own_t_gates)
{
	zend_long n;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "l", &n) == FAILURE) {
		RETURN_THROWS();
	}
	for (int g = 0; g < 3; g++) {
		for (zend_long i = 0; i < n; i++) {
			list_push(&gates_kept[g].in, i);
		}
		gates_kept[g].places += (uint16_t)n;
	}
	array_init(return_value);
	add_next_index_long(return_value, list_count(&gates_kept[0].in));
	add_next_index_long(return_value, gates_kept[2].places);
}

PHP_FUNCTION(own_t_gates_forget)
{
	ZEND_PARSE_PARAMETERS_NONE();
	for (int g = 0; g < 3; g++) {
		list_drop(&gates_kept[g].in);
		gates_kept[g].places = 0;
	}
}

PHP_FUNCTION(own_t_array)
{
	zval *from;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "a", &from) == FAILURE) {
		RETURN_THROWS();
	}
	OWN_ARR(copy);
	arr_new(&copy);
	arr_copy(&copy, Z_ARRVAL_P(from));
	zval added;
	ZVAL_LONG(&added, zend_hash_num_elements(arr_of(&copy)));
	zend_hash_next_index_insert(arr_of(&copy), &added);
	OWN_ARR(dropped);
	arr_copy(&dropped, arr_of(&copy));
	val_set_arr(return_value, &copy);
}

// Tables that are no PHP value: one that is allocated and one in place,
// each ended once whatever is asked of it.
PHP_FUNCTION(own_t_tables)
{
	zval *value;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "z", &value) == FAILURE) {
		RETURN_THROWS();
	}
	HashTable *made = NULL;
	table_new(&made, 8, ZVAL_PTR_DTOR);
	table_new(&made, 8, ZVAL_PTR_DTOR);
	HashTable in_place;
	zend_hash_init(&in_place, 8, NULL, ZVAL_PTR_DTOR, 0);
	for (int i = 0; i < 3; i++) {
		zval shared;
		ZVAL_UNDEF(&shared);
		val_share(&shared, value);
		zend_hash_next_index_insert(made, &shared);
		ZVAL_UNDEF(&shared);
		val_share(&shared, value);
		zend_hash_next_index_insert(&in_place, &shared);
	}
	zend_long count = zend_hash_num_elements(made) + zend_hash_num_elements(&in_place);
	table_end(&in_place);
	table_end(&in_place);
	table_drop(&made);
	table_drop(&made);
	RETURN_LONG(count + (made == NULL ? 100 : 0) + zend_hash_num_elements(&in_place));
}

// A string from a function that was said to make one, in a field that owns.
struct named {
	str_slot name;
};

static void name_it(str_slot *out, zend_long n)
{
	str_new(out, zend_strpprintf, 0, "number %d", (int)n);
}

PHP_FUNCTION(own_t_named)
{
	zend_long n;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "l", &n) == FAILURE) {
		RETURN_THROWS();
	}
	struct named thing = {0};
	OWN_STR(local);
	name_it(str_out(&local), n);
	name_it(str_out(&thing.name), n + 1);
	name_it(str_out(&thing.name), n + 2);
	str_move(&local, &thing.name);
	if (str_of(&thing.name) != NULL) {
		RETURN_FALSE;
	}
	val_set_str(return_value, &local);
}

PHP_FUNCTION(own_t_seen)
{
	ZEND_PARSE_PARAMETERS_NONE();
	seen_at_destruct = Z_ISUNDEF(kept) ? 1 : 0;
}

// A slot holds the last reference to an object whose destructor runs PHP
// code: the slot is empty by the time that code runs (own_t_drop_kept()
// returns what the destructor found).
PHP_FUNCTION(own_t_drop_runs_code)
{
	zval *object;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "o", &object) == FAILURE) {
		RETURN_THROWS();
	}
	seen_at_destruct = -1;
	val_share(&kept, object);
}

PHP_FUNCTION(own_t_drop_kept)
{
	ZEND_PARSE_PARAMETERS_NONE();
	val_drop(&kept);
	RETURN_LONG(seen_at_destruct);
}

// A function found once a request, in a pointer that the request's end
// forgets.
PHP_FUNCTION(own_t_known)
{
	ZEND_PARSE_PARAMETERS_NONE();
	if (connect_fn != NULL) {
		RETURN_TRUE;
	}
	connect_fn = zend_hash_str_find_ptr(EG(function_table), ZEND_STRL("own_t_connect"));
	RETURN_FALSE;
}

PHP_FUNCTION(own_t_call_known)
{
	zend_long n;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "l", &n) == FAILURE || connect_fn == NULL) {
		RETURN_THROWS();
	}
	OWN_ARGS(args, 4);
	ZVAL_STRING(arg(args, 0), "known");
	ZVAL_STRING(arg(args, 1), "host");
	ZVAL_DOUBLE(arg(args, 2), (double)n);
	array_init(arg(args, 3));
	OWN_VAL(result);
	own_call_known(connect_fn, NULL, args, &result);
	own_call_known(connect_fn, NULL, args, &result);   // the first answer is dropped
	val_move(return_value, &result);
}

// Built text that is a field of a struct, as the output that a fiber's
// capture holds is (internal/sapi/http_stream.c). The struct is a table's,
// which lets go of the text and then of the struct.
typedef struct {
	text_slot held;
	zend_long pieces;
} gathered;

static void gathered_end(zval *slot)
{
	gathered *g = Z_PTR_P(slot);
	text_drop(&g->held);
	mem_drop(g);
}

// What is built is taken out as a string, or dropped and built in again;
// what is still held at the end goes with the table.
PHP_FUNCTION(own_t_gather)
{
	zend_string *piece;
	zend_long times;
	bool take;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "Slb", &piece, &times, &take) == FAILURE) {
		RETURN_THROWS();
	}
	HashTable *all = NULL;
	table_new(&all, 8, gathered_end);
	OWN_MEM(gathered, made);
	mem_new_zeroed(made, 1);
	gathered *g = zend_hash_index_add_new_ptr(all, 7, mem_give(made));
	array_init(return_value);
	OWN_STR(before);
	str_new(&before, zend_string_init, text_span(&g->held), 0);
	arr_put_str(return_value, "before", &before);
	for (zend_long i = 0; i < times; i++) {
		smart_str_append(text_of(&g->held), piece);
		g->pieces++;
	}
	add_assoc_long(return_value, "len", (zend_long)text_len(&g->held));
	if (take) {
		OWN_STR(taken);
		str_new(&taken, smart_str_extract, text_of(&g->held));
		arr_put_str(return_value, "taken", &taken);
		add_assoc_long(return_value, "left", (zend_long)text_len(&g->held));
	} else {
		text_drop(&g->held);
		add_assoc_long(return_value, "dropped", (zend_long)text_len(&g->held));
		smart_str_appendc(text_of(&g->held), '!');
		add_assoc_long(return_value, "again", (zend_long)text_len(&g->held));
	}
	table_drop(&all);
}

// A value goes to PHP's input filter in a copy that the layer makes and
// frees: what the filter extension keeps of it is its own. The filter also
// writes the value into the array PHP has for that kind of input, which the
// script's $_GET shares by now, so an empty one stands in for it, as in
// Cairo's own code.
PHP_FUNCTION(own_t_filter)
{
	zend_string *name, *value;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "SS", &name, &value) == FAILURE) {
		RETURN_THROWS();
	}
	zval *own = &PG(http_globals)[TRACK_VARS_GET];
	OWN_VAL(held);
	val_move(&held, own);
	array_init(own);
	sapi_input_filter(PARSE_GET, ZSTR_VAL(name), ZSTR_VAL(value), ZSTR_LEN(value));
	val_move(own, &held);
}

// A call with no argument: what the function returned, or -1 with its
// exception on the way.
PHP_FUNCTION(own_t_call_none)
{
	ZEND_PARSE_PARAMETERS_NONE();
	OWN_VAL(result);
	if (!own_call_no_args("own_t_none", &result)) {
		RETURN_LONG(-1);
	}
	own_call_no_args("own_t_none", &result);   // the first answer is dropped
	val_move(return_value, &result);
}

// Keeps a value for the request in each of the thread's two places, or says
// what they hold: [the first, the second, whether any was given].
PHP_FUNCTION(own_t_keep)
{
	zval *value = NULL;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "|z", &value) == FAILURE) {
		RETURN_THROWS();
	}
	if (value != NULL) {
		val_share(&vals_kept[0], value);
		val_share(&vals_kept[1], value);
		vals_given = true;
		return;
	}
	array_init(return_value);
	for (int i = 0; i < 2; i++) {
		if (Z_ISUNDEF(vals_kept[i])) {
			add_next_index_null(return_value);   // an empty place is no element
			continue;
		}
		OWN_VAL(one);
		val_share(&one, &vals_kept[i]);
		arr_push(return_value, &one);
	}
	add_next_index_bool(return_value, vals_given);
}

// env_hook.c: a value is shared under a key that is a string of PHP's, as
// PHP's own arrays have it (the text of a number is that number), and moved
// in under a name that stays the string it is: [how many elements, whether
// the name is a key, whether the moved value left an empty place].
PHP_FUNCTION(own_t_under)
{
	zend_string *key;
	zval *val;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "Sz", &key, &val) == FAILURE) {
		RETURN_THROWS();
	}
	OWN_VAL(made);
	array_init(val_of(&made));
	arr_put_shared_under(val_of(&made), key, val);
	OWN_VAL(moved);
	val_share(&moved, val);
	arr_put_name(val_of(&made), ZSTR_VAL(key), ZSTR_LEN(key), &moved);
	HashTable *table = Z_ARRVAL_P(val_of(&made));
	array_init(return_value);
	add_next_index_long(return_value, zend_hash_num_elements(table));
	add_next_index_bool(return_value, zend_hash_str_exists(table, ZSTR_VAL(key), ZSTR_LEN(key)));
	add_next_index_bool(return_value, Z_ISUNDEF_P(val_of(&moved)));
}

// The one element that a function made, or none; a second one in the same
// owner frees the first.
PHP_FUNCTION(own_t_made)
{
	zend_long n;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "l", &n) == FAILURE) {
		RETURN_THROWS();
	}
	OWN_MEM(zend_long, one);
	mem_made(one, made_number, n);
	if (mem_count(one) == 0) {
		RETURN_NULL();
	}
	mem_made(one, made_number, mem_at(one, 0) + 1);
	RETURN_LONG(mem_at(one, 0));
}

// A field that owns memory of the process, as a persistent stream's path:
// freed, and NULL from then on.
PHP_FUNCTION(own_t_process_memory)
{
	ZEND_PARSE_PARAMETERS_NONE();
	struct { char *path; } stream = {php_path("tcp://db.internal:5432")};
	mem_drop_persistent(stream.path);
	mem_drop_persistent(stream.path);          // nothing to free
	RETURN_BOOL(stream.path == NULL);
}

static void piece_out(zval *out, const char *bytes, int len)
{
	ZVAL_STRINGL(out, bytes, len);
}

// More text of the thread's, and a piece of what was built so far as a
// function with an int for the length takes it: [its length, the piece].
PHP_FUNCTION(own_t_text)
{
	zend_string *more;
	zend_long at, len;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "Sll", &more, &at, &len) == FAILURE) {
		RETURN_THROWS();
	}
	smart_str_append(text_of(&text_kept), more);
	OWN_VAL(piece);
	piece_out(val_of(&piece), text_piece_int(&text_kept, at, len));
	array_init(return_value);
	add_next_index_long(return_value, (zend_long)text_len(&text_kept));
	arr_push(return_value, &piece);
}

PHP_FUNCTION(own_t_text_drop)
{
	ZEND_PARSE_PARAMETERS_NONE();
	text_drop(&text_kept);
}

// Bytes written over a piece of text that was built: the text afterwards.
PHP_FUNCTION(own_t_overwrite)
{
	zend_string *built, *over;
	zend_long at;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "SlS", &built, &at, &over) == FAILURE) {
		RETURN_THROWS();
	}
	OWN_TEXT(text);
	smart_str_append(text_of(&text), built);
	text_overwrite_at(text_of(&text), (size_t)at, ZSTR_VAL(over), ZSTR_LEN(over));
	piece_out(return_value, text_span_int(&text));
}

// An argument of a call that its reader may not write: the type of each.
static void types_of(const zend_execute_data *call, zval *out)
{
	array_init(out);
	for (uint32_t i = 1; i <= ZEND_CALL_NUM_ARGS(call); i++) {
		add_next_index_long(out, Z_TYPE_P(call_arg(call, i)));
	}
}

PHP_FUNCTION(own_t_call_args)
{
	zval *a, *b;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "zz", &a, &b) == FAILURE) {
		RETURN_THROWS();
	}
	types_of(execute_data, return_value);
}

// The type of one argument of this call, by its number.
PHP_FUNCTION(own_t_call_arg)
{
	zval *value;
	zend_long n;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "zl", &value, &n) == FAILURE) {
		RETURN_THROWS();
	}
	RETURN_LONG(Z_TYPE_P(call_arg(execute_data, (uint32_t)n)));
}

PHP_FUNCTION(own_t_request_ended)
{
	ZEND_PARSE_PARAMETERS_NONE();
	own_request_ended();
}

static const zend_function_entry functions[] = {
	PHP_FE(own_t_dial, dial_args)
	PHP_FE(own_t_dial_hand, dial_args)
	PHP_FE(own_t_sum, one_arg)
	PHP_FE(own_t_sum_hand, one_arg)
	PHP_FE(own_t_push, one_arg)
	PHP_FE(own_t_push_hand, one_arg)
	PHP_FE(own_t_pin, two_args)
	PHP_FE(own_t_verbs, two_args)
	PHP_FE(own_t_host, one_arg)
	PHP_FE(own_t_json, one_arg)
	PHP_FE(own_t_memory, two_args)
	PHP_FE(own_t_libc, two_args)
	PHP_FE(own_t_moves, no_args)
	PHP_FE(own_t_off_thread, no_args)
	PHP_FE(own_t_libc_held, no_args)
	PHP_FE(own_t_list, two_args)
	PHP_FE(own_t_list_forget, no_args)
	PHP_FE(own_t_object_new, one_arg)
	PHP_FE(own_t_gates, one_arg)
	PHP_FE(own_t_gates_forget, no_args)
	PHP_FE(own_t_buffer, two_args)
	PHP_FE(own_t_object, one_arg)
	PHP_FE(own_t_array, one_arg)
	PHP_FE(own_t_tables, one_arg)
	PHP_FE(own_t_named, one_arg)
	PHP_FE(own_t_seen, no_args)
	PHP_FE(own_t_drop_runs_code, one_arg)
	PHP_FE(own_t_drop_kept, no_args)
	PHP_FE(own_t_known, no_args)
	PHP_FE(own_t_call_known, one_arg)
	PHP_FE(own_t_gather, three_args)
	PHP_FE(own_t_call_none, no_args)
	PHP_FE(own_t_filter, two_args)
	PHP_FE(own_t_keep, one_or_none)
	PHP_FE(own_t_under, two_args)
	PHP_FE(own_t_made, one_arg)
	PHP_FE(own_t_process_memory, no_args)
	PHP_FE(own_t_text, three_args)
	PHP_FE(own_t_text_drop, no_args)
	PHP_FE(own_t_overwrite, three_args)
	PHP_FE(own_t_call_args, two_args)
	PHP_FE(own_t_call_arg, two_args)
	PHP_FE(own_t_request_ended, no_args)
	PHP_FE_END
};

zend_module_entry own_module_entry = {
	STANDARD_MODULE_HEADER, "own", functions, NULL, NULL, NULL, NULL, NULL, "1", STANDARD_MODULE_PROPERTIES
};
ZEND_GET_MODULE(own)
