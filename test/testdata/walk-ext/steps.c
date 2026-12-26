// A walk of own_walk.h beside PHP's own loop with the array held by hand,
// each over an array of as many elements as the caller names, with a mark
// (SIGUSR1) before the first walk and after each one. test/own_walk_steps_linux_test.go
// counts the instructions that run between the marks. No PHP is linked: a
// walk reads where the elements are, how many there are and whether the
// array is a list, and lets go of no last count.
#include <php.h>
#include <signal.h>

zend_long values_by_hand(zend_array *array)
{
	zend_long total = 0;
	zval *item;
	GC_TRY_ADDREF(array);
	ZEND_HASH_FOREACH_VAL(array, item) {
		total += Z_LVAL_P(item);
	} ZEND_HASH_FOREACH_END();
	zend_array_release(array);
	return total;
}

zend_long keys_by_hand(zend_array *array)
{
	zend_long total = 0;
	zend_ulong h;
	zend_string *key;
	zval *item;
	GC_TRY_ADDREF(array);
	ZEND_HASH_FOREACH_KEY_VAL(array, h, key, item) {
		total += Z_LVAL_P(item) + (key != NULL ? (zend_long)ZSTR_LEN(key) : (zend_long)h);
	} ZEND_HASH_FOREACH_END();
	zend_array_release(array);
	return total;
}

zend_long values_on_the_layer(zend_array *array);
zend_long keys_on_the_layer(zend_array *array);

ZEND_API void ZEND_FASTCALL zend_array_destroy(HashTable *array)
{
	(void)array;
	abort();
}

// The numbers 0 to n - 1: a list, or a map with one name for every element.
static bool fill(zend_array *array, bool list, uint32_t n)
{
	zend_string *name = calloc(1, sizeof(zend_string) + 8);
	void *places = calloc((size_t)n + 1, sizeof(Bucket));
	if (name == NULL || places == NULL) {
		return false;
	}
	ZSTR_LEN(name) = 4;
	memcpy(ZSTR_VAL(name), "name", 4);

	memset(array, 0, sizeof(*array));
	GC_SET_REFCOUNT(array, 1);
	GC_TYPE_INFO(array) = GC_ARRAY;
	array->nNumUsed = n;
	array->nNumOfElements = n;
	HT_FLAGS(array) = HASH_FLAG_STATIC_KEYS | (list ? HASH_FLAG_PACKED : 0);
	array->arData = places;
#if PHP_VERSION_ID >= 80200
	if (list) {
		for (uint32_t i = 0; i < n; i++) {
			ZVAL_LONG(&array->arPacked[i], i);
		}
		return true;
	}
#endif
	for (uint32_t i = 0; i < n; i++) {
		ZVAL_LONG(&array->arData[i].val, i);
		array->arData[i].h = i;
		array->arData[i].key = list ? NULL : name;
	}
	return true;
}

// A mark stops the program for whoever traces it, and is nothing otherwise.
static void mark(int signal)
{
	(void)signal;
}

// steps list|map <elements>: 0 when each walk on the layer found what PHP's
// loop found and gave its count back.
int main(int argc, char **argv)
{
	// Called through a table that may change, so the compiler makes each
	// walk for any array, as it does in a file of Cairo's.
	static zend_long (*volatile walks[])(zend_array *) = {
		values_by_hand, values_on_the_layer, keys_by_hand, keys_on_the_layer,
	};
	zend_array array;
	if (argc != 3 || !fill(&array, strcmp(argv[1], "list") == 0, (uint32_t)atoi(argv[2]))) {
		return 2;
	}
	zend_long found[4];
	signal(SIGUSR1, mark);
	raise(SIGUSR1);
	for (size_t i = 0; i < 4; i++) {
		found[i] = walks[i](&array);
		raise(SIGUSR1);
	}
	zend_long n = array.nNumUsed;
	bool same = found[0] == n * (n - 1) / 2 && found[1] == found[0] && found[3] == found[2];
	return same && GC_REFCOUNT(&array) == 1 ? 0 : 1;
}

#include "../../../internal/core/own.h"

zend_long values_on_the_layer(zend_array *array)
{
	zend_long total = 0;
	zval *item;
	EACH_VAL(array, item) {
		total += Z_LVAL_P(item);
	}
	return total;
}

zend_long keys_on_the_layer(zend_array *array)
{
	zend_long total = 0;
	zend_ulong h;
	zend_string *key;
	zval *item;
	EACH_KEY_VAL(array, h, key, item) {
		total += Z_LVAL_P(item) + (key != NULL ? (zend_long)ZSTR_LEN(key) : (zend_long)h);
	}
	return total;
}
