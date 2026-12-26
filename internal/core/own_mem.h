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
