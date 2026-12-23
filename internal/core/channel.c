// Cairo\Channel in C. See channel.h.

#include <stddef.h>
#include <stdint.h>
#include <time.h>

#include <php.h>
#include <zend_exceptions.h>
#include <zend_fibers.h>
#include <zend_interfaces.h>
#include <ext/spl/spl_exceptions.h>

#include "channel.h"
#include "fibers.h"
#include "parked.h"

#define PARKED 1  // Waits::PARKED: what the fiber waits in, for its request's probe

// One wait on a channel: a fiber parked in recv() or send(), or one case of
// a select(). In the request's memory and not on the stack of the fiber
// that waits, where a wait of parked.c is: a channel lists it, and PHP code
// can reach a channel after a fatal error has taken the stacks of the
// fibers that waited on it. A parked fiber's is freed by that fiber when it
// runs again, a case's by whoever takes it off its channel.
typedef struct node {
	struct node *next, *prev;
	zend_long id;         // of a parked fiber: its wait (cairo_park_fiber()); 0 for a case
	zend_object *waiter;  // of a case: its select()'s Cairo\Internal\Waiter, a reference
	zval key;             // of a case: its key in select()'s array
	zval value;           // what a sender gives; for a parked receiver, what it was given
	uint8_t state;        // of a parked fiber
} node;

enum { WAITING, DONE, CLOSED };

// The waits of one side of a channel, the longest first.
typedef struct {
	node *first, *last;
	HashTable *cases;  // the cases among them by their waiter's handle, for remove(); NULL until one came
} waiters;

typedef struct {
	zval *ring;            // the buffered values, the oldest at head
	size_t size, len, head;
	zend_long cap;
	bool closed;
	zend_object *context;  // of a context's done() channel: that Cairo\Context, a reference
	waiters receivers, senders;
	zend_object std;
} channel;

static zend_object_handlers handlers;

#define channel_of(obj) ((channel *)((char *)(obj) - offsetof(channel, std)))
#define THIS_CHANNEL channel_of(Z_OBJ_P(ZEND_THIS))

static void enqueue(waiters *q, node *n)
{
	n->next = NULL;
	n->prev = q->last;
	*(q->last != NULL ? &q->last->next : &q->first) = n;
	q->last = n;
}

static void dequeue(waiters *q, node *n)
{
	*(n->prev != NULL ? &n->prev->next : &q->first) = n->next;
	*(n->next != NULL ? &n->next->prev : &q->last) = n->prev;
}

// Takes a case off its channel. It stays the caller's to discard().
static void detach(waiters *q, node *n)
{
	dequeue(q, n);
	zend_hash_index_del(q->cases, n->waiter->handle);
}

static void discard(node *n)
{
	zval_ptr_dtor(&n->key);
	zval_ptr_dtor(&n->value);
	OBJ_RELEASE(n->waiter);
	efree(n);
}

// The cases that left their channel during one call, until the channel is
// in order again: letting go of what a case holds can run a destructor of
// the app's, which may use this very channel.
typedef struct {
	node *first;
} aside;

static void set_aside(aside *left, node *n)
{
	n->next = left->first;
	left->first = n;
}

static void discard_all(aside *left)
{
	for (node *n; (n = left->first) != NULL;) {
		left->first = n->next;
		discard(n);
	}
}

// $waiter->wake($key, $value, $ok) for a case that can go: whether that
// completed its select(). Not when another case has: its fiber has not run
// since, so this case is still listed. The method is Cairo's own and calls
// nothing but cairo_wake().
static bool wake_case(node *n, zval *value, bool ok)
{
	zend_function *wake = zend_hash_str_find_ptr(&n->waiter->ce->function_table, ZEND_STRL("wake"));
	zval ret, argv[3];
	ZVAL_UNDEF(&ret);
	ZVAL_COPY_VALUE(&argv[0], &n->key);
	if (value != NULL) {
		ZVAL_COPY_VALUE(&argv[1], value);
	} else {
		ZVAL_NULL(&argv[1]);
	}
	ZVAL_BOOL(&argv[2], ok);
	if (wake != NULL) {
		zend_call_known_instance_method(wake, n->waiter, &ret, 3, argv);
	}
	bool woke = Z_TYPE(ret) == IS_TRUE;
	zval_ptr_dtor(&ret);
	return woke;
}

static zend_class_entry *class_named(const char *name, size_t len)
{
	zend_string *s = zend_string_init(name, len, 0);
	zend_class_entry *ce = zend_lookup_class(s);
	zend_string_release(s);
	return ce;
}

// new Cairo\Channel\Closed(), which channel.php declares. False with an
// exception thrown.
static bool closed_error(zval *error)
{
	zend_class_entry *ce = class_named(ZEND_STRL("Cairo\\Channel\\Closed"));
	if (ce == NULL || object_init_ex(error, ce) != SUCCESS) {
		if (EG(exception) == NULL) {
			zend_throw_error(NULL, "channel closed");
		}
		return false;
	}
	if (ce->constructor != NULL) {
		zend_call_known_instance_method_with_0_params(ce->constructor, Z_OBJ_P(error), NULL);
	}
	if (EG(exception) != NULL) {
		zval_ptr_dtor(error);
		return false;
	}
	return true;
}

static void throw_closed(void)
{
	zval error;
	if (closed_error(&error)) {
		zend_throw_exception_object(&error);
	}
}

// Makes room for one more value. The ring grows with what is buffered, up
// to the capacity, which an app may have named far above what it ever
// buffers.
static void grow(channel *c)
{
	size_t size = c->size == 0 ? 8 : c->size * 2;
	if ((zend_ulong)size > (zend_ulong)c->cap) {
		size = (size_t)c->cap;
	}
	zval *ring = safe_emalloc(size, sizeof(zval), 0);
	for (size_t i = 0; i < c->len; i++) {
		size_t from = c->head + i;
		ZVAL_COPY_VALUE(&ring[i], &c->ring[from >= c->size ? from - c->size : from]);
	}
	if (c->ring != NULL) {
		efree(c->ring);
	}
	c->ring = ring;
	c->size = size;
	c->head = 0;
}

// Buffers value, which becomes the channel's. There is room: len < cap.
static void put(channel *c, zval *value)
{
	if (c->len == c->size) {
		grow(c);
	}
	size_t at = c->head + c->len;
	ZVAL_COPY_VALUE(&c->ring[at >= c->size ? at - c->size : at], value);
	c->len++;
}

// Takes the oldest buffered value, which becomes the caller's.
static void shift(channel *c, zval *into)
{
	ZVAL_COPY_VALUE(into, &c->ring[c->head]);
	c->head = c->head + 1 == c->size ? 0 : c->head + 1;
	c->len--;
}

// Takes the value of the sender that waits longest, which then goes on:
// false when none waits.
static bool from_sender(channel *c, zval *into, aside *left)
{
	for (node *s; (s = c->senders.first) != NULL;) {
		if (s->waiter == NULL) {
			dequeue(&c->senders, s);
			ZVAL_COPY_VALUE(into, &s->value);
			ZVAL_UNDEF(&s->value);
			s->state = DONE;
			cairo_parked_wake(s->id);
			return true;
		}
		detach(&c->senders, s);
		bool woke = wake_case(s, NULL, true);
		if (woke) {
			ZVAL_COPY_VALUE(into, &s->value);
			ZVAL_UNDEF(&s->value);
		}
		set_aside(left, s);
		if (woke) {
			return true;
		}
	}
	return false;
}

// Hands value to the receiver that waits longest, which then goes on:
// false when none waits.
static bool to_receiver(channel *c, zval *value, aside *left)
{
	for (node *r; (r = c->receivers.first) != NULL;) {
		if (r->waiter == NULL) {
			dequeue(&c->receivers, r);
			ZVAL_COPY(&r->value, value);
			r->state = DONE;
			cairo_parked_wake(r->id);
			return true;
		}
		detach(&c->receivers, r);
		bool woke = wake_case(r, value, true);
		set_aside(left, r);
		if (woke) {
			return true;
		}
	}
	return false;
}

// The channel is closed, or the context of a done() channel has ended:
// every receiver that waits learns that no value comes.
static void end_receivers(channel *c, aside *left)
{
	for (node *r; (r = c->receivers.first) != NULL;) {
		if (r->waiter == NULL) {
			dequeue(&c->receivers, r);
			r->state = CLOSED;
			cairo_parked_wake(r->id);
		} else {
			detach(&c->receivers, r);
			wake_case(r, NULL, false);
			set_aside(left, r);
		}
	}
}

// Every sender that waits gets Channel\Closed.
static void end_senders(channel *c, aside *left)
{
	for (node *s; (s = c->senders.first) != NULL;) {
		if (s->waiter == NULL) {
			dequeue(&c->senders, s);
			s->state = CLOSED;
			cairo_parked_wake(s->id);
			continue;
		}
		detach(&c->senders, s);
		zend_function *fail = zend_hash_str_find_ptr(&s->waiter->ce->function_table, ZEND_STRL("fail"));
		zval error;
		if (fail != NULL && closed_error(&error)) {
			zend_call_known_instance_method_with_1_params(fail, s->waiter, NULL, &error);
			zval_ptr_dtor(&error);
		}
		set_aside(left, s);
	}
}

static bool is_closed(channel *c)
{
	if (c->context == NULL) {
		return c->closed;
	}
	zval ended;
	ZVAL_UNDEF(&ended);
	zend_call_method_with_0_params(c->context, c->context->ce, NULL, "endedas", &ended);
	bool closed = Z_TYPE(ended) == IS_STRING;
	zval_ptr_dtor(&ended);
	return closed;
}

enum { GONE, SHUT, WAIT, THREW };  // a value went; the channel is closed; nothing can go now; an exception

// Receives now if a value is there, as recv() does before it waits.
static int taken(channel *c, zval *into, aside *left)
{
	if (c->len > 0) {
		shift(c, into);
		// Room now: the longest waiting sender fills it.
		zval next;
		if (c->senders.first != NULL && from_sender(c, &next, left)) {
			put(c, &next);
		}
		return GONE;
	}
	if (c->senders.first != NULL && from_sender(c, into, left)) {
		return GONE;
	}
	if (EG(exception) != NULL) {
		return THREW;
	}
	return is_closed(c) ? SHUT : WAIT;
}

static int take(channel *c, zval *into)
{
	aside left = {NULL};
	int how = taken(c, into, &left);
	discard_all(&left);
	return how;
}

// Sends now if a receiver waits or there is room, as send() does before it
// waits.
static int given(channel *c, zval *value, aside *left)
{
	if (c->context != NULL) {
		zend_throw_exception(spl_ce_LogicException, "cannot send on a context's done() channel", 0);
		return THREW;
	}
	if (c->closed) {
		throw_closed();
		return THREW;
	}
	if (c->receivers.first != NULL && to_receiver(c, value, left)) {
		return GONE;
	}
	if (EG(exception) != NULL) {
		return THREW;
	}
	if ((zend_ulong)c->len < (zend_ulong)c->cap) {
		zval copy;
		ZVAL_COPY(&copy, value);
		put(c, &copy);
		return GONE;
	}
	return WAIT;
}

static int give(channel *c, zval *value)
{
	aside left = {NULL};
	int how = given(c, value, &left);
	discard_all(&left);
	return how;
}

// Where a Cairo\Context keeps what a wait asks it for: the places of its
// properties, which are the same in every thread and every request, looked
// up once for the thread. The methods that decide (endedAs(),
// deadlineTick(), Waits::exceptionOf()) are PHP's and are called when a
// context has ended or has no tick yet; a fiber that waits under a live
// context reads four properties.
static __thread struct {
	uint32_t request, ended, parent, detached, deadline, tick;
	bool known, missing;
} at;

static bool place_of(zend_class_entry *ce, const char *name, size_t len, uint32_t *offset)
{
	zend_property_info *info = zend_hash_str_find_ptr(&ce->properties_info, name, len);
	if (info == NULL || (info->flags & ZEND_ACC_STATIC)) {
		return false;
	}
	*offset = info->offset;
	return true;
}

// Whether context is a Cairo\Context whose properties are where C reads
// them. The class is asked by its name at every wait: an object of another
// class must never be read at these places.
static bool readable(zend_object *context)
{
	zend_class_entry *ce = context->ce;
	if (!zend_string_equals_literal(ce->name, "Cairo\\Context")) {
		return false;
	}
	if (!at.known && !at.missing) {
		at.known = place_of(ce, ZEND_STRL("requestId"), &at.request) && place_of(ce, ZEND_STRL("ended"), &at.ended)
			&& place_of(ce, ZEND_STRL("parent"), &at.parent) && place_of(ce, ZEND_STRL("detached"), &at.detached)
			&& place_of(ce, ZEND_STRL("deadline"), &at.deadline) && place_of(ce, ZEND_STRL("tick"), &at.tick);
		at.missing = !at.known;
	}
	return at.known;
}

static int64_t now(void)
{
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);  // the clock of hrtime(), which a context's tick is on
	return (int64_t)ts.tv_sec * 1000000000 + ts.tv_nsec;
}

// Throws what a wait under context throws when it has ended
// (Waits::exceptionOf()): false when it has not.
static bool throw_ended(zend_object *context)
{
	zval how, self, error;
	ZVAL_UNDEF(&how);
	zend_call_method_with_0_params(context, context->ce, NULL, "endedas", &how);
	if (Z_TYPE(how) != IS_STRING) {
		zval_ptr_dtor(&how);
		return EG(exception) != NULL;
	}
	zend_class_entry *waits = class_named(ZEND_STRL("Cairo\\Internal\\Waits"));
	ZVAL_UNDEF(&error);
	ZVAL_OBJ(&self, context);
	if (waits != NULL) {
		zend_call_method_with_2_params(NULL, waits, NULL, "exceptionof", &error, &self, &how);
	}
	zval_ptr_dtor(&how);
	if (Z_TYPE(error) == IS_OBJECT && EG(exception) == NULL) {
		zend_throw_exception_object(&error);
	} else {
		zval_ptr_dtor(&error);
		if (EG(exception) == NULL) {
			zend_throw_error(NULL, "the context has ended");
		}
	}
	return true;
}

typedef struct {
	zend_object *context;
	zend_long request;
	int64_t until;
} under;

enum { PARK, ELSEWHERE, ENDED };

// How the code that runs can wait on c. PARK: it is a fiber of a request,
// which parks under *u. ELSEWHERE: select() decides, which knows the
// thread's own stack, the code outside every request and the deadline of a
// done() channel's context. ENDED, with its exception thrown: its context
// has ended.
static int where_to_wait(const channel *c, under *u)
{
	zend_object *context = c->context == NULL && EG(active_fiber) != NULL ? cairo_fiber_current() : NULL;
	if (context == NULL || !readable(context) || Z_TYPE_P(OBJ_PROP(context, at.request)) != IS_LONG) {
		return ELSEWHERE;
	}
	u->context = context;
	u->request = Z_LVAL_P(OBJ_PROP(context, at.request));
	u->until = INT64_MAX;
	if (u->request == 0) {
		return ELSEWHERE;
	}
	bool ended = false;
	for (zend_object *up = context; up != NULL && !ended;) {
		ended = Z_TYPE_P(OBJ_PROP(up, at.ended)) == IS_STRING;
		zval *parent = OBJ_PROP(up, at.parent);
		up = Z_TYPE_P(OBJ_PROP(up, at.detached)) != IS_TRUE && Z_TYPE_P(parent) == IS_OBJECT ? Z_OBJ_P(parent) : NULL;
	}
	if (!ended && Z_TYPE_P(OBJ_PROP(context, at.deadline)) == IS_DOUBLE) {
		zval *tick = OBJ_PROP(context, at.tick);
		if (Z_TYPE_P(tick) != IS_LONG) {
			zval ret;
			ZVAL_UNDEF(&ret);
			zend_call_method_with_0_params(context, context->ce, NULL, "deadlinetick", &ret);
			zval_ptr_dtor(&ret);
			if (EG(exception) != NULL) {
				return ENDED;
			}
			if (Z_TYPE_P(tick) != IS_LONG) {
				return ELSEWHERE;
			}
		}
		u->until = Z_LVAL_P(tick);
		ended = now() >= u->until;
	}
	return ended && throw_ended(context) ? ENDED : PARK;
}

// A wait of the running fiber on q, which the caller parks.
static node *waiting(waiters *q)
{
	// Above every id that Waits gives out (Waits::$lastId), for the thread's life.
	static __thread zend_long last;
	if (last == 0) {
		last = (zend_long)1 << 62;
	}
	node *n = ecalloc(1, sizeof(node));
	n->id = ++last;
	enqueue(q, n);
	return n;
}

// select() with the one case, a receive when value is NULL, into result:
// false with an exception thrown.
static bool select_one(zval *this, zval *value, zval *result)
{
	zend_function *select = zend_hash_str_find_ptr(EG(function_table), ZEND_STRL("cairo\\select"));
	if (select == NULL) {
		zend_throw_error(NULL, "Cairo\\select() is not declared");
		return false;
	}
	zval cases, pair;
	array_init_size(&cases, 1);
	Z_ADDREF_P(this);
	if (value == NULL) {
		add_next_index_zval(&cases, this);
	} else {
		array_init_size(&pair, 2);
		add_next_index_zval(&pair, this);
		Z_TRY_ADDREF_P(value);
		add_next_index_zval(&pair, value);
		add_next_index_zval(&cases, &pair);
	}
	ZVAL_UNDEF(result);
	zend_call_known_function(select, NULL, NULL, result, 1, &cases, NULL);
	zval_ptr_dtor(&cases);
	if (EG(exception) != NULL || Z_TYPE_P(result) != IS_ARRAY) {
		zval_ptr_dtor(result);
		return false;
	}
	return true;
}

// recv() when it must wait. A fiber of a request parks on the channel,
// under its context: no select(), no waiter object, and the only deadline
// is its context's.
static void recv_waits(channel *c, zval *this, zval *return_value)
{
	under u;
	int where = where_to_wait(c, &u);
	if (where == ELSEWHERE) {
		zval got, *value, *ok;
		if (!select_one(this, NULL, &got)) {
			return;
		}
		value = zend_hash_index_find(Z_ARRVAL(got), 1);
		ok = zend_hash_index_find(Z_ARRVAL(got), 2);
		if (value != NULL && ok != NULL && Z_TYPE_P(ok) == IS_TRUE) {
			ZVAL_COPY(return_value, value);
		} else {
			throw_closed();
		}
		zval_ptr_dtor(&got);
		return;
	}
	if (where == ENDED) {
		return;
	}
	node *n = waiting(&c->receivers);
	cairo_park_fiber(n->id, u.context, u.request, u.until, PARKED);
	if (n->state == WAITING) {
		dequeue(&c->receivers, n);
	}
	int state = n->state;
	zval value;
	ZVAL_COPY_VALUE(&value, &n->value);
	efree(n);
	if (EG(exception) != NULL) {  // the fiber could not suspend, or is being destroyed
		zval_ptr_dtor(&value);
	} else if (state == DONE) {
		ZVAL_COPY_VALUE(return_value, &value);
	} else if (state == CLOSED || !throw_ended(u.context)) {
		throw_closed();  // also for a fiber that other code resumed, as recv() always had it
	}
}

// send() when it must wait, as recv_waits() is for recv().
static void send_waits(channel *c, zval *this, zval *value)
{
	under u;
	int where = where_to_wait(c, &u);
	if (where == ELSEWHERE) {
		zval got;
		if (select_one(this, value, &got)) {
			zval_ptr_dtor(&got);
		}
		return;
	}
	if (where == ENDED) {
		return;
	}
	node *n = waiting(&c->senders);
	ZVAL_COPY(&n->value, value);
	cairo_park_fiber(n->id, u.context, u.request, u.until, PARKED);
	if (n->state == WAITING) {
		dequeue(&c->senders, n);
	}
	int state = n->state;
	zval_ptr_dtor(&n->value);  // not taken; a receiver that took it left nothing here
	efree(n);
	if (EG(exception) != NULL) {
		return;
	}
	if (state == CLOSED) {
		throw_closed();
	} else if (state == WAITING) {
		throw_ended(u.context);  // a fiber that other code resumed goes on, as send() always had it
	}
}

// __construct(int $capacity = 0)
static ZEND_METHOD(Cairo_Internal_ChannelCore, __construct)
{
	zend_long cap = 0;
	ZEND_PARSE_PARAMETERS_START(0, 1)
		Z_PARAM_OPTIONAL
		Z_PARAM_LONG(cap)
	ZEND_PARSE_PARAMETERS_END();
	if (cap < 0) {
		zend_throw_exception(spl_ce_InvalidArgumentException, "capacity must be 0 or more", 0);
		return;
	}
	THIS_CHANNEL->cap = cap;
}

// send(mixed $value): void
static ZEND_METHOD(Cairo_Internal_ChannelCore, send)
{
	zval *value;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_ZVAL(value)
	ZEND_PARSE_PARAMETERS_END();
	ZVAL_DEREF(value);
	channel *c = THIS_CHANNEL;
	if (give(c, value) == WAIT) {
		send_waits(c, ZEND_THIS, value);
	}
}

// recv(): mixed
static ZEND_METHOD(Cairo_Internal_ChannelCore, recv)
{
	ZEND_PARSE_PARAMETERS_NONE();
	channel *c = THIS_CHANNEL;
	switch (take(c, return_value)) {
	case SHUT:
		throw_closed();
		break;
	case WAIT:
		recv_waits(c, ZEND_THIS, return_value);
		break;
	}
}

// pollRecv(): array
// Receives without waiting: [true, value, ok], ok false for a channel that
// is closed and drained, or [false] when nothing can be received now.
static ZEND_METHOD(Cairo_Internal_ChannelCore, pollRecv)
{
	ZEND_PARSE_PARAMETERS_NONE();
	zval value;
	ZVAL_NULL(&value);
	int took = take(THIS_CHANNEL, &value);
	if (took == THREW) {
		return;
	}
	array_init_size(return_value, 3);
	add_next_index_bool(return_value, took != WAIT);
	if (took != WAIT) {
		add_next_index_zval(return_value, &value);
		add_next_index_bool(return_value, took == GONE);
	}
}

// pollSend(mixed $value): bool
// Sends without waiting: whether the value was taken.
static ZEND_METHOD(Cairo_Internal_ChannelCore, pollSend)
{
	zval *value;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_ZVAL(value)
	ZEND_PARSE_PARAMETERS_END();
	ZVAL_DEREF(value);
	int gave = give(THIS_CHANNEL, value);
	if (gave != THREW) {
		RETURN_BOOL(gave == GONE);
	}
}

// shut(): void
// close(): the receivers that wait learn it, the senders get Channel\Closed.
static ZEND_METHOD(Cairo_Internal_ChannelCore, shut)
{
	ZEND_PARSE_PARAMETERS_NONE();
	channel *c = THIS_CHANNEL;
	if (c->context != NULL) {
		zend_throw_exception(spl_ce_LogicException, "a context's done() channel closes when the context ends", 0);
		return;
	}
	if (!c->closed) {
		aside left = {NULL};
		c->closed = true;
		end_receivers(c, &left);
		end_senders(c, &left);
		discard_all(&left);
	}
}

// isShut(): bool
static ZEND_METHOD(Cairo_Internal_ChannelCore, isShut)
{
	ZEND_PARSE_PARAMETERS_NONE();
	RETURN_BOOL(is_closed(THIS_CHANNEL));
}

// buffered(): int
static ZEND_METHOD(Cairo_Internal_ChannelCore, buffered)
{
	ZEND_PARSE_PARAMETERS_NONE();
	RETURN_LONG((zend_long)THIS_CHANNEL->len);
}

// ofContext(object $context): void
// Makes it the done() channel of $context, a Cairo\Context.
static ZEND_METHOD(Cairo_Internal_ChannelCore, ofContext)
{
	zend_object *context;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_OBJ(context)
	ZEND_PARSE_PARAMETERS_END();
	channel *c = THIS_CHANNEL;
	if (c->context != NULL || !zend_string_equals_literal(context->ce->name, "Cairo\\Context")) {
		zend_argument_type_error(1, "must be the one Cairo\\Context of this channel");
		return;
	}
	GC_ADDREF(context);
	c->context = context;
}

// context(): ?object
// The context behind a done() channel.
static ZEND_METHOD(Cairo_Internal_ChannelCore, context)
{
	ZEND_PARSE_PARAMETERS_NONE();
	channel *c = THIS_CHANNEL;
	if (c->context != NULL) {
		RETURN_OBJ_COPY(c->context);
	}
}

// contextEnded(): void
// A done() channel's context ended: whoever waits on it learns.
static ZEND_METHOD(Cairo_Internal_ChannelCore, contextEnded)
{
	ZEND_PARSE_PARAMETERS_NONE();
	aside left = {NULL};
	end_receivers(THIS_CHANNEL, &left);
	discard_all(&left);
}

// Lists a case of waiter's select() on q. The same waiter again keeps its
// place, as the key of an array does.
static void add_case(waiters *q, zend_object *waiter, zval *key, zval *value)
{
	if (!zend_string_equals_literal(waiter->ce->name, "Cairo\\Internal\\Waiter")) {
		zend_argument_type_error(1, "must be of type Cairo\\Internal\\Waiter");
		return;
	}
	if (q->cases == NULL) {
		ALLOC_HASHTABLE(q->cases);
		zend_hash_init(q->cases, 8, NULL, NULL, 0);
	}
	node *n = zend_hash_index_find_ptr(q->cases, waiter->handle);
	if (n == NULL) {
		n = ecalloc(1, sizeof(node));
		zend_hash_index_add_new_ptr(q->cases, waiter->handle, n);
		GC_ADDREF(waiter);
		n->waiter = waiter;
		enqueue(q, n);
	}
	zval old_key, old_value;
	ZVAL_COPY_VALUE(&old_key, &n->key);
	ZVAL_COPY_VALUE(&old_value, &n->value);
	ZVAL_COPY(&n->key, key);
	if (value != NULL) {
		ZVAL_COPY(&n->value, value);
	} else {
		ZVAL_UNDEF(&n->value);
	}
	zval_ptr_dtor(&old_key);
	zval_ptr_dtor(&old_value);
}

// addReceiver(Waiter $waiter, int|string $key): void
static ZEND_METHOD(Cairo_Internal_ChannelCore, addReceiver)
{
	zend_object *waiter;
	zval *key;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_OBJ(waiter)
		Z_PARAM_ZVAL(key)
	ZEND_PARSE_PARAMETERS_END();
	add_case(&THIS_CHANNEL->receivers, waiter, key, NULL);
}

// addSender(Waiter $waiter, int|string $key, mixed $value): void
static ZEND_METHOD(Cairo_Internal_ChannelCore, addSender)
{
	zend_object *waiter;
	zval *key, *value;
	ZEND_PARSE_PARAMETERS_START(3, 3)
		Z_PARAM_OBJ(waiter)
		Z_PARAM_ZVAL(key)
		Z_PARAM_ZVAL(value)
	ZEND_PARSE_PARAMETERS_END();
	ZVAL_DEREF(value);
	add_case(&THIS_CHANNEL->senders, waiter, key, value);
}

static void remove_case(waiters *q, const zend_object *waiter)
{
	node *n = q->cases != NULL ? zend_hash_index_find_ptr(q->cases, waiter->handle) : NULL;
	if (n != NULL) {
		detach(q, n);
		discard(n);
	}
}

// remove(Waiter $waiter): void
// Takes the cases of $waiter's select() off the channel.
static ZEND_METHOD(Cairo_Internal_ChannelCore, remove)
{
	zend_object *waiter;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_OBJ(waiter)
	ZEND_PARSE_PARAMETERS_END();
	channel *c = THIS_CHANNEL;
	remove_case(&c->receivers, waiter);
	remove_case(&c->senders, waiter);
}

static zend_object *channel_create(zend_class_entry *ce)
{
	channel *c = zend_object_alloc(sizeof(channel), ce);
	zend_object_std_init(&c->std, ce);
	object_properties_init(&c->std, ce);
	c->std.handlers = &handlers;
	return &c->std;
}

// The cases that are still listed go with the channel. The wait of a parked
// fiber is that fiber's to free, and none is listed here but after a fatal
// error, when no fiber runs again and PHP drops the request's memory.
static void free_waiters(waiters *q)
{
	for (node *n = q->first, *next; n != NULL; n = next) {
		next = n->next;
		if (n->waiter != NULL) {
			discard(n);
		}
	}
	if (q->cases != NULL) {
		zend_hash_destroy(q->cases);
		FREE_HASHTABLE(q->cases);
	}
}

static void channel_free(zend_object *obj)
{
	channel *c = channel_of(obj);
	// First, as PHP's own collections have it: it ends the weak references
	// to the channel, and the destructor of a value that goes below would
	// get a channel through one that is freed when this returns.
	zend_object_std_dtor(obj);
	while (c->len > 0) {
		zval value;
		shift(c, &value);
		zval_ptr_dtor(&value);
	}
	if (c->ring != NULL) {
		efree(c->ring);
	}
	free_waiters(&c->receivers);
	free_waiters(&c->senders);
	if (c->context != NULL) {
		OBJ_RELEASE(c->context);
	}
}

static void gc_waiters(zend_get_gc_buffer *buffer, const waiters *q)
{
	for (node *n = q->first; n != NULL; n = n->next) {
		zend_get_gc_buffer_add_zval(buffer, &n->value);
		if (n->waiter != NULL) {
			zend_get_gc_buffer_add_obj(buffer, n->waiter);
		}
	}
}

// What a channel holds, for PHP's cycle collector: a value can lead back to
// its channel.
static HashTable *channel_gc(zend_object *obj, zval **table, int *n)
{
	channel *c = channel_of(obj);
	zend_get_gc_buffer *buffer = zend_get_gc_buffer_create();
	for (size_t i = 0; i < c->len; i++) {
		size_t at = c->head + i;
		zend_get_gc_buffer_add_zval(buffer, &c->ring[at >= c->size ? at - c->size : at]);
	}
	gc_waiters(buffer, &c->receivers);
	gc_waiters(buffer, &c->senders);
	if (c->context != NULL) {
		zend_get_gc_buffer_add_obj(buffer, c->context);
	}
	if (obj->properties == NULL) {  // else PHP reads the declared properties from that table
		for (int i = 0; i < obj->ce->default_properties_count; i++) {
			zend_get_gc_buffer_add_zval(buffer, OBJ_PROP_NUM(obj, i));
		}
	}
	zend_get_gc_buffer_use(buffer, table, n);
	return obj->properties;
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_construct, 0, 0, 0)
	ZEND_ARG_TYPE_INFO_WITH_DEFAULT_VALUE(0, capacity, IS_LONG, 0, "0")
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_send, 0, 1, IS_VOID, 0)
	ZEND_ARG_TYPE_INFO(0, value, IS_MIXED, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_recv, 0, 0, IS_MIXED, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_poll_recv, 0, 0, IS_ARRAY, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_poll_send, 0, 1, _IS_BOOL, 0)
	ZEND_ARG_TYPE_INFO(0, value, IS_MIXED, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_void, 0, 0, IS_VOID, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_bool, 0, 0, _IS_BOOL, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_int, 0, 0, IS_LONG, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_of_context, 0, 1, IS_VOID, 0)
	ZEND_ARG_TYPE_INFO(0, context, IS_OBJECT, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_context, 0, 0, IS_OBJECT, 1)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_add_receiver, 0, 2, IS_VOID, 0)
	ZEND_ARG_TYPE_INFO(0, waiter, IS_OBJECT, 0)
	ZEND_ARG_TYPE_MASK(0, key, MAY_BE_LONG | MAY_BE_STRING, NULL)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_add_sender, 0, 3, IS_VOID, 0)
	ZEND_ARG_TYPE_INFO(0, waiter, IS_OBJECT, 0)
	ZEND_ARG_TYPE_MASK(0, key, MAY_BE_LONG | MAY_BE_STRING, NULL)
	ZEND_ARG_TYPE_INFO(0, value, IS_MIXED, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_remove, 0, 1, IS_VOID, 0)
	ZEND_ARG_TYPE_INFO(0, waiter, IS_OBJECT, 0)
ZEND_END_ARG_INFO()

#define CHANNEL_ME(name, arginfo) ZEND_ME(Cairo_Internal_ChannelCore, name, arginfo, ZEND_ACC_PUBLIC | ZEND_ACC_FINAL)

static const zend_function_entry methods[] = {
	ZEND_ME(Cairo_Internal_ChannelCore, __construct, arginfo_construct, ZEND_ACC_PUBLIC)
	CHANNEL_ME(send, arginfo_send)
	CHANNEL_ME(recv, arginfo_recv)
	CHANNEL_ME(pollRecv, arginfo_poll_recv)
	CHANNEL_ME(pollSend, arginfo_poll_send)
	CHANNEL_ME(shut, arginfo_void)
	CHANNEL_ME(isShut, arginfo_bool)
	CHANNEL_ME(buffered, arginfo_int)
	CHANNEL_ME(ofContext, arginfo_of_context)
	CHANNEL_ME(context, arginfo_context)
	CHANNEL_ME(contextEnded, arginfo_void)
	CHANNEL_ME(addReceiver, arginfo_add_receiver)
	CHANNEL_ME(addSender, arginfo_add_sender)
	CHANNEL_ME(remove, arginfo_remove)
	ZEND_FE_END
};

void cairo_channel_startup(void)
{
	// A class declared in PHP gets methods written in C only from a parent,
	// as Cairo\Context gets current() (fibers.c).
	zend_class_entry ce;
	INIT_CLASS_ENTRY(ce, "Cairo\\Internal\\ChannelCore", methods);
	zend_class_entry *registered = zend_register_internal_class(&ce);
	// A copy of a channel would share the fibers that wait on the first, and
	// one that was serialized would come back without what C keeps.
	registered->ce_flags |= ZEND_ACC_EXPLICIT_ABSTRACT_CLASS | ZEND_ACC_NOT_SERIALIZABLE;
	registered->create_object = channel_create;
	memcpy(&handlers, zend_get_std_object_handlers(), sizeof(handlers));
	handlers.offset = offsetof(channel, std);
	handlers.free_obj = channel_free;
	handlers.get_gc = channel_gc;
	handlers.clone_obj = NULL;
}
