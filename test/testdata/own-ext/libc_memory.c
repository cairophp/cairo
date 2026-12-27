// A part of own.c, which includes it: memory of libc that this code makes.
// Not a file of its own for the compiler: the extension is one file.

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
	OWN_LIBC_MEM(zend_long, other);
	made = made && libc_mem_new(other, 3);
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
		// To a place that holds memory, which is freed, and back with the
		// count: the first place has none meanwhile.
		libc_mem_move(other, numbers);
		total += (zend_long)libc_mem_count(numbers);
		libc_mem_move(numbers, other);
		libc_mem_move(numbers, numbers);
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
	add_next_index_long(return_value, (zend_long)(libc_list_count(&list) + libc_mem_count(numbers) + libc_mem_count(other)));
}

static unsigned int fill_ints(int *at, unsigned int count)
{
	for (unsigned int i = 0; i < count; i++) {
		at[i] = (int)i;
	}
	return count;
}

// A place that the layer cannot declare keeps an element: its maker gives
// it, and an owner takes it back from the function that was said to return
// what was given.
static __thread void *elsewhere;
static chain_link *kept_elsewhere(void)
{
	chain_link *l = elsewhere;
	elsewhere = NULL;
	return l;
}
// unsafe: `elsewhere` holds what given_away() gave it, or nothing.
MAKES_LIBC_ONE(kept_elsewhere);

static zend_long given_away(void)
{
	OWN_LIBC_ONE(chain_link, one);
	OWN_LIBC_ONE(chain_link, back);
	void *again;
	libc_give(elsewhere, one);                     // an owner with none gives none
	bool none = elsewhere == NULL;
	if (!libc_one(one)) {
		return 0;
	}
	libc_at(one).number = 7;
	libc_give(elsewhere, one);                     // the owner has none now, and frees none
	libc_give(again, one);
	libc_one_new(back, kept_elsewhere);
	zend_long seen = libc_at(back).number * 10 + (none && again == NULL);
	libc_one_new(back, kept_elsewhere);            // nothing is there: what the owner had is freed
	return seen;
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
	// A copy, and then a copy of its own second half over it: made before
	// the first is freed.
	OWN_LIBC_MEM(int, copy);
	if (seen == 212187 && libc_mem_copy(copy, libc_mem_first(room, 8), 8) && libc_mem_copy(copy, libc_mem_first(copy, 8) + 4, 4)
		&& libc_mem_copy(room, NULL, 0)) {
		seen = seen * 10 + libc_mem_at(copy, 2) + (zend_long)libc_mem_count(copy) + (zend_long)libc_mem_count(room) - 9;
	}
	libc_drop(a);
	libc_drop(b);
	return seen * 100 + given_away();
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

// An element with bytes behind it (OWN_LIBC_TAILED), as a message between
// two threads is one: made and filled by one side, given to a queue, and
// freed by whoever takes it out. `how` leaves with the element still owned,
// or reaches past the end in the way it names.
typedef struct note {
	struct note *next;
	int32_t kind;
	uint32_t len;
	char text[];
} note;

static note *notes;   // the queue: what was given waits here

static note *note_taken(void)
{
	note *first = notes;
	if (first != NULL) {
		notes = first->next;
	}
	return first;
}
// unsafe: what libc_tailed_give() handed to the queue is its taker's to free.
MAKES_LIBC(note_taken);

PHP_FUNCTION(own_t_tailed)
{
	zend_string *text, *how;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_STR(text)
		Z_PARAM_STR(how)
	ZEND_PARSE_PARAMETERS_END();
	size_t n = ZSTR_LEN(text);
	volatile size_t past = 2;   // what the compiler knows to be past the end does not compile
	OWN_LIBC_TAILED(note, made);
	if (!libc_tailed_new(made, n + 2)) {
		RETURN_FALSE;
	}
	libc_tailed_set(made, kind, 7);
	libc_tailed_set(made, len, (uint32_t)(n + 2));
	libc_tailed_write(made, text, 0, "<", 1);
	if (zend_string_equals_literal(how, "range")) {
		libc_tailed_write(made, text, 1, ZSTR_VAL(text), n + past);
	}
	if (zend_string_equals_literal(how, "at")) {
		libc_tailed_write(made, text, n + past + 1, ">", 1);
	}
	libc_tailed_write(made, text, 1, ZSTR_VAL(text), n);
	libc_tailed_write(made, text, 1 + n, ">", 1);
	if (zend_string_equals_literal(how, "kept")) {
		RETURN_TRUE;   // with the element: its owner frees it
	}
	note *given = libc_tailed_give(made);
	given->next = notes;
	notes = given;
	libc_tailed_write(made, text, 0, "", 0);   // nothing, to an owner that has none
	if (zend_string_equals_literal(how, "set")) {
		libc_tailed_set(made, kind, 8);
	}
	if (zend_string_equals_literal(how, "write")) {
		libc_tailed_write(made, text, 0, "x", past - 1);
	}
	OWN_LIBC(note, taken);
	libc_new(taken, note_taken);
	const note *got = libc_of(taken);
	if (got == NULL || got->kind != 7 || got->next != NULL) {
		RETURN_FALSE;
	}
	RETURN_STRINGL(got->text, got->len);
}
