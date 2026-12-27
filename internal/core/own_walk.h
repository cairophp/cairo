// own_walk.h: a loop over an array or a table, for a file on own.h.
//
// PHP's own loops (ZEND_HASH_FOREACH_*) take the table's first element and
// its length before the first step and count on from there. The body of a
// loop often runs code that is not the file's: a value that is made a string
// calls __toString(), a value that is let go of runs a destructor. That code
// can write to the array, or let go of the last count of it, and the loop
// goes on in memory that was freed.
//
// EACH_VAL(), EACH_KEY_VAL() and EACH_STR_KEY_VAL() walk a PHP array and
// hold a count of it until the loop is left, by any way out. PHP copies an
// array with two counts before it writes to it, so a write by anyone else
// goes to a copy of theirs: the walk reads the array as it was when it
// began, whatever the body runs. Nothing of the array changes meanwhile, so
// the walk is PHP's own: where the elements are and how large one is are
// read once, and a step moves a pointer. What the hold costs is a count up
// and a count down for a loop, and nothing for an element. The file's own C
// writes to no array that it walks: PHP's functions that write to an array
// in place refuse one with two counts in a debug build (HT_ASSERT_RC1).
//
// EACH_PTR() walks a table that is no PHP value (the thread's, a struct's),
// which has no count that a writer asks. It keeps no pointer into the table
// from one step to the next and reads the table again each time, so the body
// may add to the table and take from it: the walk may then miss an element
// or meet one that was added, it takes no more steps than the table had
// places when it began, and no step reads memory that was freed. The table
// itself has to outlive the walk.
//
// The variables are the caller's, as for PHP's loops, and what they point to
// is borrowed for one turn of the body. `break`, `continue` and `return`
// work as in any loop of C. own_forbid.h takes PHP's loops away in a file on
// the layer; a form that is not here gets its word when a file needs it.
#ifndef CAIRO_OWN_WALK_H
#define CAIRO_OWN_WALK_H

// A walk of an array that is held: the array, the place of this step, how
// many places are left, the number of this place (a list's element is
// stored under it), and the size of a place, which is a list's or a map's.
// The loop is PHP's own, a count that goes down beside a pointer that goes
// up, which the compilers know best; the number of the place counts up
// beside them, because one worked out from the count that is left made Clang
// keep a second, wider counter.
typedef struct {
	zend_array *own_wa_;
	zval *own_wz_;
	uint32_t own_wc_;
	uint32_t own_wi_;
	size_t own_ws_;
} own_walk;

OWN_FN_ own_walk own_walk_held_(zend_array *array)
{
	// An immutable array has no count, and nobody writes to it.
	GC_TRY_ADDREF(array);
	size_t place = sizeof(Bucket);
#if PHP_VERSION_ID >= 80200
	// PHP 8.2 gave a list (a packed array) places without a key.
	if (HT_IS_PACKED(array)) {
		place = sizeof(zval);
	}
#endif
	return (own_walk){array, (zval *)array->arData, array->nNumUsed, 0, place};
}

// The end of a walk that holds: the last count, where everyone else let go
// meanwhile.
OWN_FN_ void own_walk_end_(own_walk *w)
{
	zend_array_release(w->own_wa_);
}

// On to the next place, after the body.
OWN_FN_ void own_walk_on_(own_walk *w)
{
	w->own_wz_ = (zval *)((char *)w->own_wz_ + w->own_ws_);
	w->own_wc_--;
	w->own_wi_++;
}

// Whether this place is empty: an element that was taken out leaves its
// place behind.
OWN_FN_ bool own_walk_empty_(const own_walk *w)
{
	return Z_TYPE_P(w->own_wz_) == IS_UNDEF;
}

// What the element of this step is stored under: a name, or a number and no
// name.
OWN_FN_ zend_string *own_walk_key_(const own_walk *w, zend_ulong *h)
{
	if (w->own_ws_ == sizeof(zval)) {
		*h = w->own_wi_;
		return NULL;
	}
	const Bucket *b = (const Bucket *)w->own_wz_;
	*h = b->h;
	return b->key;
}

OWN_FN_ zend_string *own_walk_str_key_(const own_walk *w)
{
	return w->own_ws_ == sizeof(zval) ? NULL : ((const Bucket *)w->own_wz_)->key;
}

// A walk of a table that anyone may write to: the table, the place of the
// next step, how many places the table had at the start, and the element of
// this step, which is all that is kept of the table.
typedef struct {
	const HashTable *own_ta_;
	uint32_t own_ti_;
	uint32_t own_tn_;
	const zval *own_tz_;
} own_table_walk;

OWN_FN_ own_table_walk own_walk_table_(const HashTable *table)
{
	return (own_table_walk){table, 0, table->nNumUsed, NULL};
}

// Goes to the next element in use, which the table is asked for again.
// False at the end.
OWN_FN_ bool own_walk_table_next_(own_table_walk *w)
{
	const HashTable *t = w->own_ta_;
	while (w->own_ti_ < w->own_tn_ && w->own_ti_ < t->nNumUsed) {
		uint32_t i = w->own_ti_++;
		const zval *z = &t->arData[i].val;
#if PHP_VERSION_ID >= 80200
		if (HT_IS_PACKED(t)) {
			z = &t->arPacked[i];
		}
#endif
		if (EXPECTED(Z_TYPE_P(z) != IS_UNDEF)) {
			w->own_tz_ = z;
			return true;
		}
	}
	return false;
}

// The walk is a variable of the loop's own, which a walk inside a walk
// hides. A walk that holds lets go of its count where the loop is left. The
// loop is one loop that passes the empty places, as PHP's is: a search for
// the next element inside a loop over the elements ran one instruction more
// for an element, and Clang did not unroll it. That a place is seldom empty
// is said at the loop's own `if`: Clang drops a hint that a function
// returns, and then jumps once more for two elements. The body is the `else`
// of that `if`, so an `else` after the loop is never taken for the loop's
// own. test/own_walk_steps_linux_test.go counts the instructions that a walk
// runs for an element beside those of PHP's loop, and fails when they are
// more.
#define OWN_WALK_HELD_(array) own_walk own_w_ OWN_AT_END_(own_walk_end_) = own_walk_held_(array)
#define OWN_WALK_EACH_(array, taken) \
	for (OWN_WALK_HELD_(array); own_w_.own_wc_ > 0; own_walk_on_(&own_w_)) \
		if (UNEXPECTED(own_walk_empty_(&own_w_)) || ((taken), false)) { \
		} else

#define EACH_VAL(array, item) OWN_WALK_EACH_(array, (item) = own_w_.own_wz_)

#define EACH_KEY_VAL(array, h, key, item) \
	OWN_WALK_EACH_(array, ((item) = own_w_.own_wz_, (key) = own_walk_key_(&own_w_, &(h))))

#define EACH_STR_KEY_VAL(array, key, item) \
	OWN_WALK_EACH_(array, ((item) = own_w_.own_wz_, (key) = own_walk_str_key_(&own_w_)))

// Whether a table of properties has no value at this step: an element that
// points to the object's own slot is that slot, which may hold none.
OWN_FN_ bool own_walk_no_property_(zval **item)
{
	if (EXPECTED(Z_TYPE_P(*item) != IS_INDIRECT)) {
		return false;
	}
	*item = Z_INDIRECT_P(*item);
	return Z_TYPE_P(*item) == IS_UNDEF;
}

// The walk of EACH_KEY_VAL() for a table that may be an object's properties.
// The walk holds the table and not the object, whose slots such an element
// points into: whoever walks an object's own table holds the object as long.
#define EACH_KEY_VAL_IND(array, h, key, item) \
	for (OWN_WALK_HELD_(array); own_w_.own_wc_ > 0; own_walk_on_(&own_w_)) \
		if (UNEXPECTED(own_walk_empty_(&own_w_)) || \
		    ((item) = own_w_.own_wz_, (key) = own_walk_key_(&own_w_, &(h)), own_walk_no_property_(&(item)))) { \
		} else

#define EACH_PTR(table, item) \
	for (own_table_walk own_w_ = own_walk_table_(table); \
	     own_walk_table_next_(&own_w_) && ((item) = Z_PTR_P(own_w_.own_tz_), true);)

// The number that the element of this step is under, in a table whose keys
// are numbers.
OWN_FN_ zend_ulong own_walk_table_num_(const own_table_walk *w)
{
#if PHP_VERSION_ID >= 80200
	if (HT_IS_PACKED(w->own_ta_)) {
		return (zend_ulong)(w->own_tz_ - w->own_ta_->arPacked);
	}
#endif
	return ((const Bucket *)w->own_tz_)->h;
}

// The name that the element of this step is under, or NULL for one under a
// number.
OWN_FN_ zend_string *own_walk_table_key_(const own_table_walk *w)
{
#if PHP_VERSION_ID >= 80200
	if (HT_IS_PACKED(w->own_ta_)) {
		return NULL;
	}
#endif
	return ((const Bucket *)w->own_tz_)->key;
}
// The same walk with each element's name, which is borrowed for the step as
// the element is: a body that takes the element out reads its name before.
#define EACH_STR_KEY_PTR(table, key, item) \
	for (own_table_walk own_w_ = own_walk_table_(table); \
	     own_walk_table_next_(&own_w_) && \
	     ((item) = Z_PTR_P(own_w_.own_tz_), (key) = own_walk_table_key_(&own_w_), true);)
// The same walk with each element's number, for a body that takes elements
// out of the table by it.
#define EACH_NUM_PTR(table, h, item) \
	for (own_table_walk own_w_ = own_walk_table_(table); \
	     own_walk_table_next_(&own_w_) && \
	     ((item) = Z_PTR_P(own_w_.own_tz_), (h) = own_walk_table_num_(&own_w_), true);)

#endif
