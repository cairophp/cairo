// own_mem.h: memory that knows its size (a part of own.h, which includes it).
//
// Owned memory is reached through its owner, which has the count: an index
// is checked against it, a range that is written is checked against it, and
// what a function is given to fill is the pointer with its size, as two
// arguments that are written as one word. No word hands out a pointer that
// can be written through and kept: a borrowed one is const.
//
// A check that fails ends the PHP request with a fatal error, before the
// byte is touched. An index the compiler knows to be wrong does not compile
// (in a build that optimizes).
#ifndef CAIRO_OWN_MEM_H
#define CAIRO_OWN_MEM_H

static ZEND_COLD ZEND_NORETURN __attribute__((noinline, unused)) void own_fault_past_(size_t at, size_t count)
{
	if (tsrm_get_ls_cache() == NULL) {
		// A thread that has no PHP has no request to end: the process ends.
		fprintf(stderr, "cairo: C code reached for element %zu of memory that has %zu:"
			" stopped before it was touched (a bug in Cairo, please report it)\n", at, count);
		abort();
	}
	zend_error_noreturn(E_ERROR, "cairo: C code reached for element %zu of memory that has %zu:"
		" stopped before it was touched (a bug in Cairo, please report it)", at, count);
}

extern void own_never_past_(void) __attribute__((error("own.h: this index is past the end of the memory")));

// A file that defines OWN_PROVES_INDEX says that the compiler sees every
// index of its code to be inside: a check that it kept is an error there
// (GCC names the line of the index). For the loops that have to stay free
// of the check (test/testdata/own-ext/proved), and to see what a loop pays.
#ifdef OWN_PROVES_INDEX
extern void own_index_kept_(void) __attribute__((error("own.h: the check of this index stayed in the code")));
#define own_index_past_(i, count) own_index_kept_()
#else
#define own_index_past_(i, count) own_fault_past_(i, count)
#endif

// An index is checked in the width that C compares it with its count in. A
// loop tells the compiler `i < count` of the two values it compared, not of
// wider copies of them: checked as size_t, the index of a loop over a list's
// count (32 bits) kept its check where the loop followed the pushes (GCC 13:
// two instructions an element), and whether a loop lost it was left to the
// passes that came later. A negative index is past the end in either width.
#define OWN_INDEX_FN_(name, type) \
	OWN_FN_ type name(type i, type count) \
	{ \
		if (__builtin_constant_p(i >= count) && i >= count) { \
			own_never_past_(); \
		} \
		if (UNEXPECTED(i >= count)) { \
			own_index_past_(i, count); \
		} \
		return i; \
	}
OWN_INDEX_FN_(own_index_, size_t)
OWN_INDEX_FN_(own_index32_, uint32_t)
// A signed index is checked as a signed number, for the same reason: a loop
// that counts to the size its memory was asked with (`i < n` after
// mem_new(m, n)) says nothing of the two as unsigned numbers, and kept its
// check. A count past PTRDIFF_MAX, which no memory has, is negative there
// and lets no index through.
OWN_FN_ size_t own_index_signed_(ptrdiff_t i, ptrdiff_t count)
{
	if (__builtin_constant_p(i < 0 || i >= count) && (i < 0 || i >= count)) {
		own_never_past_();
	}
	if (UNEXPECTED(i < 0 || i >= count)) {
		own_index_past_((size_t)i, (size_t)count);
	}
	return (size_t)i;
}
#define own_signed_(i) ((__typeof__(i))-1 < (__typeof__(i))0)
#define own_at_(i, count) \
	(sizeof(i) <= sizeof(uint32_t) && sizeof(count) <= sizeof(uint32_t) \
		? (size_t)own_index32_((i), (count)) \
		: own_signed_(i) ? own_index_signed_((i), (ptrdiff_t)(count)) : own_index_((i), (count)))

// `len` elements from `at` on are inside `count`.
OWN_FN_ void own_range_(size_t at, size_t len, size_t count)
{
	if (__builtin_constant_p(at > count || len > count - at) && (at > count || len > count - at)) {
		own_never_past_();
	}
	if (UNEXPECTED(at > count || len > count - at)) {
		own_fault_past_(at > count ? at : at + len, count);
	}
}

// A count as the second of two arguments. Where it is not one (a span
// assigned to a pointer), both compilers stop: this one at the unused
// result, GCC at the unused member.
#ifdef __clang__
OWN_FN_ __attribute__((warn_unused_result)) size_t own_count_(size_t count) { return count; }
#else
#define own_count_(count) (count)
#endif

// ---- memory of the request (emalloc) ----------------------------------------
// OWN_MEM(type, m): a local that owns `count` elements of the type, or none.

OWN_FN_ void own_mem_end_(void *owner)
{
	void *mem = *(void **)owner;
	if (mem != NULL) {
		efree(mem);
	}
}
#define OWN_MEM(type, name) \
	struct { type *own_p_; size_t own_n_; OWN_NO_COPY_; } name OWN_AT_END_(own_mem_end_) = {0}

OWN_FN_ void *own_mem_alloc_(size_t count, size_t size, bool zeroed)
{
	return zeroed ? ecalloc(count, size) : safe_emalloc(count, size, 0);
}
OWN_FN_ void *own_mem_again_(void *memory, size_t count, size_t size)
{
	return safe_erealloc(memory, count, size, 0);
}
#define OWN_MEM_NEW_(name, count, zeroed) \
	({ \
		size_t own_c_new_ = (count); \
		own_mem_end_(&(name)); \
		(name).own_p_ = NULL; \
		(name).own_n_ = 0; \
		(name).own_p_ = own_mem_alloc_(own_c_new_, sizeof(*(name).own_p_), zeroed); \
		(name).own_n_ = own_c_new_; \
	})
// `count` elements, the old memory dropped. The size is checked: a count
// that overflows is PHP's fatal error, not a short buffer.
#define mem_new(name, count) OWN_MEM_NEW_(name, count, false)
#define mem_new_zeroed(name, count) OWN_MEM_NEW_(name, count, true)
// The same elements in memory of another count. What is new is not set.
#define mem_grow(name, count) \
	({ \
		size_t own_c_new_ = (count); \
		(name).own_p_ = own_mem_again_((name).own_p_, own_c_new_, sizeof(*(name).own_p_)); \
		(name).own_n_ = own_c_new_; \
	})

// The owner takes the one element that maker(...) returns, or none where it
// returns NULL: a function that was said to return memory of the request
// for its caller to free (MAKES_MEM). The old memory is dropped once the
// function has returned, so its arguments may read it. What the element
// holds besides is the caller's to end before the owner goes.
#define mem_made(name, maker, ...) \
	({ \
		OWN_SAID_(MAKES_MEM, maker); \
		__typeof__((name).own_p_) own_made_ = maker(__VA_ARGS__); \
		own_mem_end_(&(name)); \
		(name).own_p_ = own_made_; \
		(name).own_n_ = own_made_ != NULL; \
	})
MAKES_MEM(zend_compile_file);

#define mem_count(name) ((name).own_n_ + (size_t)0)
// Element i, to read or to write: checked against the count.
#define mem_at(name, i) ((name).own_p_[own_at_((i), (name).own_n_)])
// The memory and its count, as the two arguments of a function that fills
// or reads elements, and the same in bytes.
#define mem_span(name) (name).own_p_, own_count_((name).own_n_)
#define mem_bytes(name) (void *)(name).own_p_, own_count_((name).own_n_ * sizeof(*(name).own_p_))
// Borrowed for reading: good while the owner holds it, and const.
#define mem_of(name) ((const __typeof__(*(name).own_p_) *)(name).own_p_)

OWN_FN_ void own_mem_write_(void *to, size_t size, size_t count, size_t at, const void *from, size_t len)
{
	own_range_(at, len, count);
	if (len > 0) {
		memcpy((char *)to + at * size, from, len * size);
	}
}
// Copies `len` elements in, from element `at` on: checked against the count.
#define mem_write(name, at, from, len) \
	own_mem_write_((name).own_p_, sizeof(*(name).own_p_), (name).own_n_, at, from, len)

// The memory leaves its owner for a place of PHP's or a table that frees it.
#define mem_give(name) \
	({ \
		__typeof__((name).own_p_) own_given_ = (name).own_p_; \
		(name).own_p_ = NULL; \
		(name).own_n_ = 0; \
		own_given_; \
	})

OWN_FN_ void own_mem_free_(void *memory)
{
	if (memory != NULL) {
		efree(memory);
	}
}
// A field that owns memory of the request: freed and set to NULL.
#define mem_drop(field) \
	({ \
		__typeof__(&(field)) own_f_ = &(field); \
		void *own_given_ = *own_f_; \
		*own_f_ = NULL; \
		own_mem_free_(own_given_); \
	})

OWN_FN_ void own_mem_free_persistent_(void *memory)
{
	if (memory != NULL) {
		pefree(memory, 1);
	}
}
// A field of PHP's that owns memory of the process (a persistent stream's
// path, which PHP frees with pefree(..., 1)): freed and set to NULL.
#define mem_drop_persistent(field) \
	({ \
		__typeof__(&(field)) own_f_ = &(field); \
		void *own_given_ = *own_f_; \
		*own_f_ = NULL; \
		own_mem_free_persistent_(own_given_); \
	})
// From one field that owns memory to another, which frees what it had; the
// first is NULL then. Both are the request's, or both the process's.
#define OWN_MEM_MOVE_(to, from, free_fn) \
	({ \
		__typeof__(&(to)) own_to_ = &(to); \
		__typeof__(&(from)) own_f_ = &(from); \
		if ((void *)own_to_ != (void *)own_f_) { \
			void *own_given_ = *own_to_; \
			*own_to_ = *own_f_; \
			*own_f_ = NULL; \
			if (own_given_ != (void *)*own_to_) { \
				free_fn(own_given_); \
			} \
		} \
	})
#define mem_move(to, from) OWN_MEM_MOVE_(to, from, own_mem_free_)
#define mem_move_persistent(to, from) OWN_MEM_MOVE_(to, from, own_mem_free_persistent_)

// ---- a value for PHP's input filter -----------------------------------------
// sapi_module.input_filter takes a value in memory of the request, which it
// may free to leave another in its place, and its caller frees what is there
// afterwards (php_sapi_filter() of ext/filter does so, and PHP's own callers
// in main/php_variables.c are written for it). sapi_input_filter() makes the
// copy and frees what is left, so no file holds memory whose owner changes
// under it. It is for what the filter keeps of a value itself (ext/filter's
// copies, which filter_input() reads): what the filter made of the value is
// dropped.
OWN_FN_ void own_input_filter_(int arg, const char *name, const char *bytes, size_t len)
{
	char *value = estrndup(bytes, len);
	size_t made;
	sapi_module.input_filter(arg, name, &value, len, &made);
	efree(value);
}
#define sapi_input_filter(arg, name, bytes, len) own_input_filter_(arg, name, bytes, len)

// ---- memory of libc (malloc), as Go hands it over ---------------------------
// OWN_LIBC(type, m): a local that owns it. Its size is the other side's
// secret, so it is read and never written.

OWN_FN_ void own_libc_end_(void *owner) { free(*(void **)owner); }
// The two kinds keep their pointer under two names, so the memory of one is
// never handed to the other's allocator: mem_new() of an OWN_LIBC owner does
// not compile.
#define OWN_LIBC(type, name) struct { type *own_c_; OWN_NO_COPY_; } name OWN_AT_END_(own_libc_end_) = {0}
#define libc_of(name) ((const __typeof__(*(name).own_c_) *)(name).own_c_)
// The owner takes what maker(...) returns: a function that was said to
// return memory for its caller to free (MAKES_LIBC).
#define libc_new(name, maker, ...) \
	(OWN_SAID_(MAKES_LIBC, maker), own_libc_end_(&(name)), (name).own_c_ = NULL, \
		(void)((name).own_c_ = maker(__VA_ARGS__)))
// Where a function writes a pointer to memory that its caller is to free,
// and was said to (FILLS_LIBC).
#define libc_out(name, filler) \
	(OWN_SAID_(FILLS_LIBC, filler), own_libc_end_(&(name)), (name).own_c_ = NULL, &(name).own_c_)

// ---- memory of libc that this code makes ------------------------------------
// What outlives a PHP request (a connection's table, what a thread keeps for
// a library) and what is made where PHP's error for want of memory would be
// a jump across a library's code (its callback) is libc's. A word that asks
// libc for memory is true when it got it and false when there is none:
// nothing here raises PHP's error for it.

OWN_FN_ void *own_libc_zeroed_(size_t count, size_t size) { return calloc(count, size); }
// A copy of `count` elements: NULL when there is no memory for them, or
// more is asked for than memory can be.
OWN_FN_ void *own_libc_copy_(const void *from, size_t count, size_t size)
{
	size_t bytes;
	if (__builtin_mul_overflow(count, size, &bytes)) {
		return NULL;
	}
	void *made = malloc(bytes);
	if (made != NULL) {
		memcpy(made, from, bytes);
	}
	return made;
}
OWN_FN_ void own_libc_free_(void *memory) { free(memory); }
// NULL when there is no memory for `count` elements, and the old memory
// stays. Never asked for none, which realloc() may answer by freeing.
OWN_FN_ void *own_libc_again_(void *memory, size_t count, size_t size)
{
	size_t bytes;
	if (count == 0 || __builtin_mul_overflow(count, size, &bytes)) {
		return NULL;
	}
	return realloc(memory, bytes);
}

// OWN_LIBC_ONE(type, m): a local that owns one element this code made (a
// node of a table, a record), or none. What the element owns besides is its
// maker's to end before the owner goes. Under a name of its own: memory that
// Go handed over is never taken for one element, and never written.
#define OWN_LIBC_ONE(type, name) struct { type *own_c1_; OWN_NO_COPY_; } name OWN_AT_END_(own_libc_end_) = {0}
// One zeroed element, what the owner had dropped.
#define libc_one(name) \
	({ \
		own_libc_end_(&(name)); \
		(name).own_c1_ = NULL; \
		(name).own_c1_ = own_libc_zeroed_(1, sizeof(*(name).own_c1_)); \
		(name).own_c1_ != NULL; \
	})
// The owner's element, to read and to write. An owner that has none (it
// was kept by a slot, or never made) is a reach past the end.
#define libc_at(name) \
	(*({ \
		__typeof__((name).own_c1_) own_e_ = (name).own_c1_; \
		if (UNEXPECTED(own_e_ == NULL)) { \
			own_fault_past_(0, 0); \
		} \
		own_e_; \
	}))

// LIBC_SLOT(type, name) declares `name`, the type of a place that owns one
// such element or none: a field, an entry of a table, a variable of the
// thread. Only the words here write it, and it is not assigned: an element
// has one place at a time, and a pointer to it beside that (a list's way
// back, a parameter) is borrowed. The element's own type may be declared
// later, so a struct has a slot for the next of its kind.
#define LIBC_SLOT(type, name) typedef struct name { type *own_c1_; OWN_NO_COPY_; } name
// The element in a slot, borrowed, or NULL.
#define libc_in(slot) ((slot).own_c1_ + 0)
// The owner takes what the slot had, which is empty then.
#define libc_take(name, slot) \
	({ \
		__typeof__(&(slot)) own_sl_ = &(slot); \
		__typeof__((name).own_c1_) own_taken_ = own_sl_->own_c1_; \
		own_sl_->own_c1_ = NULL; \
		own_libc_end_(&(name)); \
		(name).own_c1_ = own_taken_; \
	})
// The slot takes what the owner had. What the slot had is freed: a slot that
// holds the rest of a chain is moved first.
#define libc_keep(slot, name) \
	({ \
		__typeof__(&(slot)) own_sl_ = &(slot); \
		void *own_gone_ = own_sl_->own_c1_; \
		own_sl_->own_c1_ = (name).own_c1_; \
		(name).own_c1_ = NULL; \
		own_libc_free_(own_gone_); \
	})
// From one slot to another, which frees what it had.
#define libc_move(to, from) \
	({ \
		__typeof__(&(to)) own_sl_ = &(to); \
		__typeof__(&(from)) own_f_ = &(from); \
		if (own_sl_ != own_f_) { \
			void *own_gone_ = own_sl_->own_c1_; \
			own_sl_->own_c1_ = own_f_->own_c1_; \
			own_f_->own_c1_ = NULL; \
			if (own_gone_ != (void *)own_sl_->own_c1_) { \
				own_libc_free_(own_gone_); \
			} \
		} \
	})
// The element leaves for a place that the layer cannot declare (a pointer
// of PHP's, a field of a struct that files off the layer share): the owner
// has none then, and the pointer is the place's, which had none. The word
// names the place and has no value, so an element is not given to nobody.
// It comes back to an owner through libc_one_new() and nowhere else.
#define libc_give(place, name) \
	((void)((place) = (name).own_c1_, (name).own_c1_ = NULL))
// The owner takes the element that a function returns which was said to
// return one that libc_give() gave away (MAKES_LIBC_ONE): the function
// takes it out of its place, or is handed it by the code that did. Under a
// claim of its own: memory that Go handed over is never taken for one
// element. No value, as libc_new() has none: what the owner holds is not
// returned.
#define libc_one_new(name, maker, ...) \
	(OWN_SAID_(MAKES_LIBC_ONE, maker), own_libc_end_(&(name)), (name).own_c1_ = NULL, \
		(void)((name).own_c1_ = maker(__VA_ARGS__)))
// The slot is emptied, then its element is freed.
#define libc_drop(slot) \
	({ \
		__typeof__(&(slot)) own_sl_ = &(slot); \
		void *own_gone_ = own_sl_->own_c1_; \
		own_sl_->own_c1_ = NULL; \
		own_libc_free_(own_gone_); \
	})

// OWN_LIBC_TAILED(type, m): a local that owns one `type` this code made with
// bytes behind it, and knows how many: a message, whose last member is a
// `char x[]`. Its head is zeroed, and its fields are set by their names. The
// bytes are not zeroed: their maker writes each of them, with the checked
// copy, before the element leaves. No word hands out the element to write
// through, so nothing reaches the bytes but that copy.
#define OWN_LIBC_TAILED(type, name) \
	struct { type *own_ct_; size_t own_n_; OWN_NO_COPY_; } name OWN_AT_END_(own_libc_end_) = {0}
OWN_FN_ void *own_libc_tailed_(size_t head, size_t bytes)
{
	size_t all;
	void *made = __builtin_add_overflow(head, bytes, &all) ? NULL : malloc(all);
	if (made != NULL) {
		memset(made, 0, head);
	}
	return made;
}
// One element with `bytes` behind it, what the owner had dropped. False, and
// empty, when there is no memory for it.
#define libc_tailed_new(name, bytes) \
	({ \
		size_t own_b_new_ = (bytes); \
		own_libc_end_(&(name)); \
		(name).own_ct_ = NULL; \
		(name).own_n_ = 0; \
		(name).own_ct_ = own_libc_tailed_(sizeof(*(name).own_ct_), own_b_new_); \
		(name).own_n_ = (name).own_ct_ != NULL ? own_b_new_ : 0; \
		(name).own_ct_ != NULL; \
	})
// Sets a field of the head. An owner that has no element (it was given on,
// or never made) is a reach past the end. The bytes are no field: an array
// is not assigned, and what `member` names lies inside the head, so no byte
// behind it is written by its index either.
#define libc_tailed_set(name, member, value) \
	({ \
		_Static_assert(offsetof(__typeof__(*(name).own_ct_), member) + sizeof((name).own_ct_->member) \
				<= sizeof(*(name).own_ct_), \
			"own.h: libc_tailed_set() writes a field of the head, and libc_tailed_write() the bytes behind it"); \
		__typeof__((name).own_ct_) own_e_ = (name).own_ct_; \
		if (UNEXPECTED(own_e_ == NULL)) { \
			own_fault_past_(0, 0); \
		} \
		own_e_->member = (value); \
		(void)0; \
	})
// Copies `len` bytes in behind the head, from byte `at` on: checked against
// the count. `member` is the head's last one, the bytes.
#define libc_tailed_write(name, member, at, from, len) \
	({ \
		_Static_assert(__builtin_types_compatible_p(__typeof__((name).own_ct_->member), char[]) \
			&& offsetof(__typeof__(*(name).own_ct_), member) + _Alignof(__typeof__(*(name).own_ct_)) \
				> sizeof(*(name).own_ct_), \
			"own.h: the bytes behind an element are its last member, a char x[]"); \
		own_mem_write_((name).own_n_ > 0 ? (name).own_ct_->member : NULL, 1, (name).own_n_, at, from, len); \
	})
// The element leaves, with its count gone, for a place that this code does
// not own and that frees it with libc's free(): a queue to another thread.
// Nothing here reads it afterwards, as it may be freed by then, but where a
// function that was said to hand it back did (MAKES_LIBC: a call that a
// goroutine made while its fiber waited).
#define libc_tailed_give(name) \
	({ \
		__typeof__((name).own_ct_) own_given_ = (name).own_ct_; \
		(name).own_ct_ = NULL; \
		(name).own_n_ = 0; \
		own_given_; \
	})

// LIBC_MEM(type): the type of a field or a variable of the thread that owns
// `count` elements of libc's memory, or none. OWN_LIBC_MEM(type, m): a local
// that does, and frees them at every way out of its function.
#define LIBC_MEM(type) struct { type *own_cm_; size_t own_n_; OWN_NO_COPY_; }
#define OWN_LIBC_MEM(type, name) LIBC_MEM(type) name OWN_AT_END_(own_libc_end_) = {0}
// `count` zeroed elements, the old memory dropped. False, and empty, when
// there is no memory. None is asked of libc for a count of 0.
#define libc_mem_new(m, count) \
	({ \
		__typeof__(&(m)) own_m_ = &(m); \
		size_t own_c_new_ = (count); \
		void *own_gone_ = own_m_->own_cm_; \
		own_m_->own_cm_ = NULL; \
		own_m_->own_n_ = 0; \
		own_libc_free_(own_gone_); \
		if (own_c_new_ > 0) { \
			own_m_->own_cm_ = own_libc_zeroed_(own_c_new_, sizeof(*own_m_->own_cm_)); \
		} \
		own_m_->own_n_ = own_m_->own_cm_ != NULL ? own_c_new_ : 0; \
		own_c_new_ == 0 || own_m_->own_cm_ != NULL; \
	})
// The memory is made as a copy of `count` elements at `from`: every byte
// of it is written, so none is zeroed first (an answer that is copied
// whole). What the place held is freed after the copy, which may be of a
// part of it. True when the place has them, or count is 0.
#define libc_mem_copy(m, from, count) \
	({ \
		__typeof__(&(m)) own_m_ = &(m); \
		size_t own_c_new_ = (count); \
		const void *own_from_ = (from); \
		void *own_gone_ = own_m_->own_cm_; \
		own_m_->own_cm_ = own_c_new_ > 0 ? own_libc_copy_(own_from_, own_c_new_, sizeof(*own_m_->own_cm_)) : NULL; \
		own_m_->own_n_ = own_m_->own_cm_ != NULL ? own_c_new_ : 0; \
		own_libc_free_(own_gone_); \
		own_c_new_ == 0 || own_m_->own_cm_ != NULL; \
	})
#define libc_mem_count(m) ((m).own_n_ + (size_t)0)
// Element i, to read or to write: checked against the count.
#define libc_mem_at(m, i) ((m).own_cm_[own_at_((i), (m).own_n_)])
// Borrowed for reading: good while its place holds it, and const.
#define libc_mem_of(m) ((const __typeof__(*(m).own_cm_) *)(m).own_cm_)
// Its first `len` elements, borrowed for reading: checked against the count
// once, for a loop over them that then pays no check an element.
#define libc_mem_first(m, len) \
	({ \
		__typeof__(&(m)) own_m_ = &(m); \
		own_range_(0, (len), own_m_->own_n_); \
		(const __typeof__(*own_m_->own_cm_) *)own_m_->own_cm_; \
	})
// The memory and its count, as the two arguments of a function that fills
// elements.
#define libc_mem_span(m) (m).own_cm_, own_count_((m).own_n_)
// Copies `len` elements in, from element `at` on: checked against the count.
#define libc_mem_write(m, at, from, len) \
	own_mem_write_((m).own_cm_, sizeof(*(m).own_cm_), (m).own_n_, at, from, len)
// The memory leaves, with its count gone, for a place that this code does
// not own: one that frees it with libc's free(), or one that keeps it for
// the life of the process (the SAPI module's settings).
#define libc_mem_give(m) \
	({ \
		__typeof__(&(m)) own_m_ = &(m); \
		__typeof__(own_m_->own_cm_) own_given_ = own_m_->own_cm_; \
		own_m_->own_cm_ = NULL; \
		own_m_->own_n_ = 0; \
		own_given_; \
	})
#define libc_mem_drop(m) \
	({ \
		__typeof__(&(m)) own_m_ = &(m); \
		void *own_gone_ = own_m_->own_cm_; \
		own_m_->own_cm_ = NULL; \
		own_m_->own_n_ = 0; \
		own_libc_free_(own_gone_); \
	})
// From one place to another of the same elements, with its count: the first
// has none then, and what the second had is freed (a table that grew takes
// the place of the one it grew from).
#define libc_mem_move(to, from) \
	({ \
		__typeof__(&(to)) own_to_ = &(to); \
		__typeof__(&(from)) own_from_ = &(from); \
		_Static_assert(__builtin_types_compatible_p(__typeof__(own_to_->own_cm_), __typeof__(own_from_->own_cm_)), \
			"own.h: libc_mem_move() moves memory to a place of the same elements"); \
		if ((void *)own_to_ != (void *)own_from_) { \
			void *own_gone_ = own_to_->own_cm_; \
			own_to_->own_cm_ = own_from_->own_cm_; \
			own_to_->own_n_ = own_from_->own_n_; \
			own_from_->own_cm_ = NULL; \
			own_from_->own_n_ = 0; \
			own_libc_free_(own_gone_); \
		} \
	})

// LIBC_LIST(type): the type of a field or a variable that owns a list in
// libc's memory, which grows. Its elements are reached by their index, which
// is checked, as a list's of the request (below).
#define LIBC_LIST(type) struct { type *own_cl_; uint32_t own_n_; uint32_t own_cap_; OWN_NO_COPY_; }
OWN_FN_ uint32_t own_libc_list_room_(uint32_t cap)
{
	return cap == 0 ? 4 : cap > UINT32_MAX / 2 ? 0 : cap * 2;
}
// False when the list is full and there is no memory to grow: it is as it
// was, and the value is not in it.
#define libc_list_push(list, value) \
	({ \
		__typeof__(list) own_l_ = (list); \
		__typeof__(*own_l_->own_cl_) own_pushed_ = (value); \
		bool own_room_ = own_l_->own_n_ < own_l_->own_cap_; \
		if (!own_room_) { \
			uint32_t own_c_new_ = own_libc_list_room_(own_l_->own_cap_); \
			void *own_more_ = own_libc_again_(own_l_->own_cl_, own_c_new_, sizeof(*own_l_->own_cl_)); \
			if (own_more_ != NULL) { \
				own_l_->own_cl_ = own_more_; \
				own_l_->own_cap_ = own_c_new_; \
				own_room_ = true; \
			} \
		} \
		if (own_room_) { \
			own_l_->own_cl_[own_l_->own_n_++] = own_pushed_; \
		} \
		own_room_; \
	})
#define libc_list_count(list) ((list)->own_n_ + (uint32_t)0)
#define libc_list_at(list, i) ((list)->own_cl_[own_at_((i), (list)->own_n_)])
// Element i leaves, and the last one takes its place.
#define libc_list_take(list, i) \
	({ \
		__typeof__(list) own_l_ = (list); \
		size_t own_i_ = own_at_((i), own_l_->own_n_); \
		own_l_->own_cl_[own_i_] = own_l_->own_cl_[--own_l_->own_n_]; \
	})
// The list's memory is freed, and the list is empty.
#define libc_list_drop(list) \
	({ \
		__typeof__(list) own_l_ = (list); \
		void *own_gone_ = own_l_->own_cl_; \
		own_l_->own_cl_ = NULL; \
		own_l_->own_n_ = 0; \
		own_l_->own_cap_ = 0; \
		own_libc_free_(own_gone_); \
	})

// ---- a list that grows ------------------------------------------------------
// LIST(type): the type of a variable of the thread or a field that owns a
// list in the request's memory (REQUEST_LIST() of own.h declares one that
// the request's end forgets). Its elements are reached by their index, which
// is checked, so no pointer into it is left behind when it grows.

#define LIST(type) struct { type *own_p_; uint32_t own_n_; uint32_t own_cap_; }

// The room of a list that has `cap` and needs `least`: twice what it had,
// until it is enough. Only values go in and out, so a list that is a local
// stays in registers around it.
static __attribute__((noinline, unused)) uint32_t own_list_more_(uint32_t cap, size_t least)
{
	uint32_t more = cap == 0 ? 8 : cap;
	while (more < least) {
		if (UNEXPECTED(more > UINT32_MAX / 2)) {
			own_fault_past_(least, UINT32_MAX / 2);
		}
		more *= 2;
	}
	return more;
}

// The room of a list that is full and gets one element more: twice what it
// had. From the room alone, and never from the count: what the growing path
// reads of the index, the compilers keep a copy of before the jump of every
// push, and a loop of pushes with that copy there ran 17% slower than one by
// hand with GCC and 8% with Clang, in the same number of instructions
// (TestAPushKeepsNoCopyOfItsIndex). A list's count is never past its room,
// which only the words here write, so twice the room has the place.
static __attribute__((noinline, unused)) uint32_t own_list_twice_(uint32_t cap)
{
	if (cap == 0) {
		return 8;
	}
	if (UNEXPECTED(cap > UINT32_MAX / 2)) {
		own_fault_past_(cap, UINT32_MAX / 2);
	}
	return cap * 2;
}

#define list_count(list) ((list)->own_n_ + (uint32_t)0)
// Element i, to read or to write: checked against the count.
#define list_at(list, i) ((list)->own_p_[own_at_((i), (list)->own_n_)])
// Room for `count` elements, so that many are pushed without growing.
#define list_reserve(list, count) \
	({ \
		__typeof__(list) own_l_ = (list); \
		size_t own_least_ = (count); \
		if (own_least_ > own_l_->own_cap_) { \
			uint32_t own_c_new_ = own_list_more_(own_l_->own_cap_, own_least_); \
			own_l_->own_p_ = own_mem_again_(own_l_->own_p_, own_c_new_, sizeof(*own_l_->own_p_)); \
			own_l_->own_cap_ = own_c_new_; \
		} \
	})
#define list_push(list, value) \
	({ \
		__typeof__(list) own_l_ = (list); \
		__typeof__(*own_l_->own_p_) own_pushed_ = (value); \
		uint32_t own_i_ = own_l_->own_n_; \
		if (UNEXPECTED(own_i_ >= own_l_->own_cap_)) { \
			uint32_t own_c_new_ = own_list_twice_(own_l_->own_cap_); \
			own_l_->own_p_ = own_mem_again_(own_l_->own_p_, own_c_new_, sizeof(*own_l_->own_p_)); \
			own_l_->own_cap_ = own_c_new_; \
		} \
		own_l_->own_p_[own_i_] = own_pushed_; \
		own_l_->own_n_ = own_i_ + 1; \
	})

OWN_FN_ uint32_t own_list_last_(uint32_t *count)
{
	if (UNEXPECTED(*count == 0)) {
		own_fault_past_(0, 0);
	}
	return --*count;
}
// The last element, which leaves the list.
#define list_pop(list) ((list)->own_p_[own_list_last_(&(list)->own_n_)])

// The first `count` elements stay.
#define list_cut(list, count) \
	({ \
		__typeof__(list) own_l_ = (list); \
		size_t own_least_ = (count); \
		own_range_(own_least_, 0, own_l_->own_n_); \
		own_l_->own_n_ = (uint32_t)own_least_; \
	})
// Element i leaves, and the last one takes its place.
#define list_take(list, i) \
	({ \
		__typeof__(list) own_l_ = (list); \
		size_t own_i_ = own_at_((i), own_l_->own_n_); \
		own_l_->own_p_[own_i_] = own_l_->own_p_[--own_l_->own_n_]; \
	})
// The elements and their count, as the two arguments of a function.
#define list_span(list) (list)->own_p_, own_count_((list)->own_n_)

// The list's memory is freed, and the list is empty.
#define list_drop(list) \
	({ \
		__typeof__(list) own_l_ = (list); \
		void *own_given_ = own_l_->own_p_; \
		own_l_->own_p_ = NULL; \
		own_l_->own_n_ = 0; \
		own_l_->own_cap_ = 0; \
		own_mem_free_(own_given_); \
	})

// ---- a buffer of PHP's ------------------------------------------------------
// A struct of PHP's that owns a buffer has it as a pointer and its size in
// two fields (a stream's read buffer). These change both together and check
// what is written against the size.

OWN_FN_ void *own_buf_grow_(void *memory, size_t *size, size_t least, bool persistent)
{
	if (least > *size) {
		memory = perealloc(memory, least, persistent);
		*size = least;
	}
	return memory;
}
// The buffer has `least` bytes at least, from the allocator PHP grows it
// with: its own for a persistent one, the request's otherwise.
#define buf_grow(memory, size, least, persistent) ((memory) = own_buf_grow_((memory), &(size), (least), (persistent)))

OWN_FN_ void own_buf_write_(void *memory, size_t size, size_t at, const void *from, size_t len)
{
	own_range_(at, len, size);
	if (len > 0) {
		memcpy((char *)memory + at, from, len);
	}
}
// Copies `len` bytes in at `at`: checked against the size.
#define buf_write(memory, size, at, from, len) own_buf_write_((memory), (size), (at), (from), (len))

OWN_FN_ void own_buf_move_(void *memory, size_t size, size_t to, size_t from, size_t len)
{
	own_range_(to, len, size);
	own_range_(from, len, size);
	if (len > 0) {
		memmove((char *)memory + to, (char *)memory + from, len);
	}
}
// Moves `len` bytes inside the buffer: both ends checked against the size.
#define buf_move(memory, size, to, from, len) own_buf_move_((memory), (size), (to), (from), (len))

#endif
