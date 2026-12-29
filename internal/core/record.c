// The names of the structs that Go's functions return. A row that is made
// of a map asks memory for each name, hashes it and puts it in the row's
// table: for a list of rows that was most of what the list cost PHP's side.
// Here each struct has an array with its names and no values, made as PHP
// starts and only read from then on, by every thread, and a row is a copy
// of it: the one allocation and copy that PHP makes of an array literal
// that code writes to.

#include <php.h>

#include "record.h"
#include "_cgo_export.h"
#include "own.h"

// The longest name a record has (wire.MaxRecordKey).
#define MAX_KEY 255

static LIBC_MEM(HashTable) records;

void cairo_records_startup(void)
{
	int count = goRecords();
	// A record's number is its place here, so with one missing Go's results
	// could not be read: with no memory the server does not start.
	if (!libc_mem_new(records, (size_t)count)) {
		zend_error_noreturn(E_CORE_ERROR, "cairo: no memory for the names of native functions' results");
	}
	char name[MAX_KEY];
	for (int i = 0; i < count; i++) {
		HashTable *record = &libc_mem_at(records, i);
		int len;
		// As large as array_init_size() makes the array of a map.
		zend_hash_init(record, (uint32_t)goRecordFields(i), NULL, NULL, 1);
		for (int field = 0; (len = goRecordKey(i, field, name, (int)sizeof(name))) >= 0; field++) {
			zval none;
			ZVAL_NULL(&none);
			// Interned, as every name that a script has: no copy of the
			// array counts it.
			zend_hash_add_new(record, zend_string_init_interned(name, (size_t)len, 1), &none);
		}
		// As PHP marks the arrays of its compiled code: no thread writes to
		// it, and a copy is its memory as it is.
		GC_ADD_FLAGS(record, GC_IMMUTABLE);
	}
}

int cairo_record_new(uint32_t number, zval *out)
{
	if (number >= libc_mem_count(records)) {
		return FAILURE;
	}
	ZVAL_NULL(out);  // it can be a variable of C's that nothing was written to yet
	OWN_ARR(row);
	arr_copy(&row, &libc_mem_at(records, number));
	val_set_arr(out, &row);
	return SUCCESS;
}
