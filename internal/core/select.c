// Cairo\select() in C. See select.h.

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

#include <php.h>
#include <zend_exceptions.h>
#include <zend_fibers.h>
#include <ext/spl/spl_exceptions.h>

#include "channel_waits.h"
#include "fibers.h"
#include "parked.h"
#include "select.h"
#include "under.h"
#include "own.h"

#define PARKED 1  // Waits::PARKED: what the fiber waits in, for its request's probe

// One case of a select(), and its wait on its channel while the select()
// waits. It holds its channel and the value it sends: a case that is a
// reference can be given another value while the fiber waits, and the
// channel would be freed with a wait on it. The cases of a call are one
// piece of the request's memory, which the call frees: after a fatal error
// nobody does, as for the wait of a recv().
typedef struct {
	node wait;
	cairo_channel *on;
	zval channel;       // `on` as the value that holds it
	zval sent;          // the value of a send
	bool sends;
	zend_string *name;  // its key, borrowed from the array of cases, which the call holds; NULL for a number
	zend_ulong number;
	uint32_t turn;      // which case is tried at this place of the order
} pick;

// The cases let go of what they hold, once none of them is on a channel:
// a channel or a value that goes here can run a destructor of the app's.
static void let_go(pick *picks, size_t count)
{
	for (size_t i = 0; i < count; i++) {
		val_drop(&picks[i].channel);
		val_drop(&picks[i].sent);
	}
}

// Reads the cases, as many as the array has: false with an exception for
// one that is neither a Channel nor [Channel, value].
static bool read_cases(HashTable *cases, pick *picks, size_t count)
{
	size_t i = 0;
	zend_ulong number;
	zend_string *name;
	zval *item;
	EACH_KEY_VAL(cases, number, name, item) {
		ZVAL_DEREF(item);
		zval *on = item, *sent = NULL;
		if (Z_TYPE_P(item) == IS_ARRAY) {
			on = zend_hash_num_elements(Z_ARRVAL_P(item)) == 2 ? zend_hash_index_find(Z_ARRVAL_P(item), 0) : NULL;
			sent = zend_hash_index_find(Z_ARRVAL_P(item), 1);
			if (on == NULL || sent == NULL) {
				on = NULL;
			} else {
				ZVAL_DEREF(on);
				ZVAL_DEREF(sent);
			}
		}
		cairo_channel *channel = on != NULL ? cairo_channel_of(on) : NULL;
		if (channel == NULL || i >= count) {
			if (name != NULL) {
				zend_throw_exception_ex(spl_ce_InvalidArgumentException, 0,
					"select() case '%s' must be a Channel or [Channel, value]", ZSTR_VAL(name));
			} else {
				zend_throw_exception_ex(spl_ce_InvalidArgumentException, 0,
					"select() case '" ZEND_LONG_FMT "' must be a Channel or [Channel, value]", (zend_long)number);
			}
			return false;
		}
		if (cairo_channel_shared(channel)) {
			zend_throw_exception(spl_ce_LogicException,
				"select() takes no channel that the threads share by a name: receive from it in a task of its own", 0);
			return false;
		}
		picks[i].on = channel;
		val_share(&picks[i].channel, on);
		if (sent != NULL) {
			val_share(&picks[i].sent, sent);
			picks[i].sends = true;
		}
		picks[i].name = name;
		picks[i].number = number;
		i++;
	}
	return true;
}

// The next number below `below` of a sequence that is the thread's own and
// not PHP's: a select() between two mt_rand() of a seeded script leaves
// their sequence alone. It only makes the cases equally likely.
static uint32_t roll(uint32_t below)
{
	static __thread uint64_t last;
	if (last == 0) {
		last = (uint64_t)cairo_under_now() | 1;
	}
	last ^= last << 13;
	last ^= last >> 7;
	last ^= last << 17;
	return (uint32_t)((last >> 32) % below);
}

// The order the cases are tried in, another for each select(): of several
// that can go, each is as likely to, as in Go.
static void shuffle(pick *picks, size_t count)
{
	for (size_t i = 0; i < count; i++) {
		picks[i].turn = (uint32_t)i;
	}
	for (size_t i = count; i > 1; i--) {
		size_t other = roll((uint32_t)i);
		uint32_t turn = picks[i - 1].turn;
		picks[i - 1].turn = picks[other].turn;
		picks[other].turn = turn;
	}
}

// What select() returns, [key, value, ok], into a place that is empty: the
// case that went, with the value it received if any, or no case at all
// when the time was up.
static void answer(zval *into, const pick *went, zval *value, bool ok)
{
	OWN_VAL(key);
	OWN_VAL(got);
	if (went == NULL) {
		ZVAL_NULL(val_of(&key));
	} else if (went->name != NULL) {
		val_set_str_shared(&key, went->name);
	} else {
		ZVAL_LONG(val_of(&key), (zend_long)went->number);
	}
	if (value != NULL) {
		val_move(&got, value);
	} else {
		ZVAL_NULL(val_of(&got));
	}
	array_init_size(into, 3);
	arr_push(into, &key);
	arr_push(into, &got);
	add_next_index_bool(into, ok);
}

// Does the first case that can go now, in this select()'s order: true with
// its answer in `into`. False with nothing done, or with an exception: a
// send on a channel that is closed.
static bool go_now(pick *picks, size_t count, zval *into)
{
	for (size_t i = 0; i < count; i++) {
		uint32_t turn = picks[i].turn;
		if (turn >= count) {
			continue;
		}
		pick *p = &picks[turn];
		if (p->sends) {
			int gave = cairo_channel_give(p->on, &p->sent);
			if (gave == GONE) {
				answer(into, p, NULL, true);
				return true;
			}
			if (gave == THREW) {
				return false;
			}
			continue;
		}
		OWN_VAL(value);
		int took = cairo_channel_take(p->on, val_of(&value));
		if (took == GONE || took == SHUT) {
			answer(into, p, took == GONE ? val_of(&value) : NULL, took == GONE);
			return true;
		}
		if (took == THREW) {
			return false;
		}
	}
	return false;
}

// When the fiber is to look again though nothing woke it: the earliest
// deadline, after `now` and before `at`, of a context whose done() channel
// is among the receives, which closes then with nobody to say so. `at`
// when there is none.
static int64_t next_close(const pick *picks, size_t count, int64_t now, int64_t at)
{
	for (size_t i = 0; i < count; i++) {
		int64_t closes = picks[i].sends ? INT64_MAX : cairo_channel_closes_at(picks[i].on);
		if (closes > now && closes < at) {
			at = closes;
		}
	}
	return at;
}

// What a wait of the select() waits for (deadlock.h): any of its channels,
// and what C holds for it.
typedef struct {
	const pick *picks;
	size_t count;
} cases;

static void waits_on(cairo_look *look, void *wait)
{
	const cases *all = wait;
	for (size_t i = 0; i < all->count; i++) {
		cairo_deadlock_on(look, Z_OBJ(all->picks[i].channel));
		cairo_deadlock_holds(look, &all->picks[i].channel);
		if (all->picks[i].sends) {
			cairo_deadlock_holds(look, &all->picks[i].sent);
		}
	}
}

// One wait of the select(): a wait of each case on its channel, the fiber
// parked until one went, its context ended or the clock is at `at`, and
// the waits taken off again. The case that went, or NULL.
static pick *wait_once(pick *picks, size_t count, const cairo_under *u, int64_t at)
{
	zend_long id = cairo_under_wait_id();
	for (size_t i = 0; i < count; i++) {
		pick *p = &picks[i];
		p->wait = (node){.id = id, .first = &picks[0].wait};
		if (p->sends) {
			val_share(&p->wait.value, &p->sent);
		}
		cairo_channel_list(p->on, &p->wait, p->sends);
	}
	cases all = {picks, count};
	const cairo_waited on = {waits_on, &all};
	cairo_park_fiber(id, u->context, u->request, at, PARKED, &on);
	pick *went = NULL;
	for (size_t i = 0; i < count; i++) {
		pick *p = &picks[i];
		cairo_channel_unlist(p->on, &p->wait, p->sends);
		if (p->wait.state == DONE || p->wait.state == CLOSED) {
			went = p;
		}
	}
	// What a sender still has of its value goes once every case is off
	// its channel.
	for (size_t i = 0; i < count; i++) {
		if (&picks[i] != went) {
			val_drop(&picks[i].wait.value);
		}
	}
	return went;
}

// The select() must wait, as a fiber of a request under *u, until `limit`
// at most (INT64_MAX: its context's deadline alone).
static void wait_for(pick *picks, size_t count, const cairo_under *u, int64_t limit, zval *return_value)
{
	for (;;) {
		int64_t until = u->until < limit ? u->until : limit;
		int64_t at = next_close(picks, count, cairo_under_now(), until);
		pick *went = wait_once(picks, count, u, at);
		if (EG(exception) != NULL) {  // the fiber could not suspend, or is being destroyed
			if (went != NULL) {
				val_drop(&went->wait.value);
			}
			return;
		}
		if (went != NULL) {
			bool ok = went->wait.state == DONE;
			if (!ok && went->sends) {
				cairo_channel_throw_closed();
			} else {
				answer(return_value, went, ok && !went->sends ? &went->wait.value : NULL, ok);
			}
			return;
		}
		bool ended = cairo_under_has_ended(u);
		if (!ended && at == until) {
			answer(return_value, NULL, NULL, false);  // the time is up
			return;
		}
		// A done() channel among the cases is closed by now, also the one
		// of the context that ended.
		if (go_now(picks, count, return_value) || EG(exception) != NULL) {
			return;
		}
		if (ended) {
			cairo_under_throw_ended(u->context);
			return;
		}
	}
}

// The select() of cases that were read: what can go now, or the wait.
static void selected(pick *picks, size_t count, bool forever, double timeout, zval *return_value)
{
	shuffle(picks, count);
	if (go_now(picks, count, return_value) || EG(exception) != NULL) {
		return;
	}
	// A time that is not more than none (zero, negative, NAN) is none, by a
	// comparison that NAN fails.
	if (!forever && !(timeout > 0)) {
		answer(return_value, NULL, NULL, false);
		return;
	}
	cairo_under u;
	int where = cairo_under_of(EG(active_fiber) != NULL ? cairo_fiber_current() : NULL, &u);
	if (where == CAIRO_UNDER_ELSEWHERE) {
		ZVAL_NULL(return_value);
	} else if (where == CAIRO_UNDER_PARK) {
		// Thirty years or more is no limit: it would not fit the clock.
		int64_t limit = !forever && timeout < 1e9 ? cairo_under_now() + (int64_t)(timeout * 1e9) : INT64_MAX;
		wait_for(picks, count, &u, limit, return_value);
	}
}

// cairo_select(array $cases, ?float $timeout): ?array
// Cairo\select(): checks the cases, does the first that can go now, and
// otherwise waits as a fiber of a request does. Null, with nothing done,
// where the wait is not such a fiber's: Cairo\select() decides there.
PHP_FUNCTION(cairo_select)
{
	HashTable *cases;
	double timeout = 0;
	bool forever = true;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_ARRAY_HT(cases)
		Z_PARAM_DOUBLE_OR_NULL(timeout, forever)
	ZEND_PARSE_PARAMETERS_END();
	size_t count = zend_hash_num_elements(cases);
	if (count == 0 && forever) {
		zend_throw_exception(spl_ce_InvalidArgumentException, "select() with no cases and no timeout would wait forever", 0);
		RETURN_THROWS();
	}
	OWN_MEM(pick, picks);
	if (count > 0) {
		mem_new_zeroed(picks, count);
	}
	if (read_cases(cases, mem_span(picks))) {
		selected(mem_span(picks), forever, timeout, return_value);
	}
	let_go(mem_span(picks));
}
