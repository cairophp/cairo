// A PHP extension that the tests build (test/own_walk_test.go): each function
// walks an array or a table with the words of internal/core/own_walk.h, and
// check.php compares what it returns with what PHP's own loop returns.
#include <php.h>

// PHP's own loops over an array, for what the layer's walk must give and for
// its cost: every element with what it is stored under, and two sums.
static void pairs_hand(HashTable *array, zval *return_value)
{
	zend_ulong h;
	zend_string *key;
	zval *item;
	array_init(return_value);
	ZEND_HASH_FOREACH_KEY_VAL(array, h, key, item) {
		zval pair;
		array_init(&pair);
		if (key != NULL) {
			add_next_index_str(&pair, zend_string_copy(key));
		} else {
			add_next_index_long(&pair, (zend_long)h);
		}
		Z_TRY_ADDREF_P(item);
		add_next_index_zval(&pair, item);
		add_next_index_zval(return_value, &pair);
	} ZEND_HASH_FOREACH_END();
}

static void total_hand(HashTable *array, zval *return_value)
{
	zend_long total = 0;
	zval *item;
	ZEND_HASH_FOREACH_VAL(array, item) {
		total += Z_LVAL_P(item);
	} ZEND_HASH_FOREACH_END();
	ZVAL_LONG(return_value, total);
}

static void keyed_hand(HashTable *array, zval *return_value)
{
	zend_long total = 0;
	zend_ulong h;
	zend_string *key;
	zval *item;
	ZEND_HASH_FOREACH_KEY_VAL(array, h, key, item) {
		total += Z_LVAL_P(item) + (key != NULL ? (zend_long)ZSTR_LEN(key) : (zend_long)h);
	} ZEND_HASH_FOREACH_END();
	ZVAL_LONG(return_value, total);
}

#include "../../../internal/core/own.h"

static void pairs(HashTable *array, zval *return_value)
{
	zend_ulong h;
	zend_string *key;
	zval *item;
	array_init(return_value);
	EACH_KEY_VAL(array, h, key, item) {
		OWN_VAL(pair);
		array_init(val_of(&pair));
		if (key != NULL) {
			OWN_VAL(name);
			val_set_str_shared(&name, key);
			arr_push(val_of(&pair), &name);
		} else {
			add_next_index_long(val_of(&pair), (zend_long)h);
		}
		OWN_VAL(value);
		val_share(&value, item);
		arr_push(val_of(&pair), &value);
		arr_push(return_value, &pair);
	}
}

static void total(HashTable *array, zval *return_value)
{
	zend_long total = 0;
	zval *item;
	EACH_VAL(array, item) {
		total += Z_LVAL_P(item);
	}
	ZVAL_LONG(return_value, total);
}

static void keyed(HashTable *array, zval *return_value)
{
	zend_long total = 0;
	zend_ulong h;
	zend_string *key;
	zval *item;
	EACH_KEY_VAL(array, h, key, item) {
		total += Z_LVAL_P(item) + (key != NULL ? (zend_long)ZSTR_LEN(key) : (zend_long)h);
	}
	ZVAL_LONG(return_value, total);
}

// The names alone, null where an element is stored under a number, and a
// walk inside a walk: the lists of a list, each counted.
static void names(HashTable *array, zval *return_value)
{
	zend_string *key;
	zval *item, *inner;
	array_init(return_value);
	EACH_STR_KEY_VAL(array, key, item) {
		zend_long inside = 0;
		if (Z_TYPE_P(item) == IS_ARRAY) {
			EACH_VAL(Z_ARRVAL_P(item), inner) {
				inside += Z_TYPE_P(inner) != IS_NULL;
			}
		}
		OWN_VAL(pair);
		array_init(val_of(&pair));
		if (key != NULL) {
			OWN_VAL(name);
			val_set_str_shared(&name, key);
			arr_push(val_of(&pair), &name);
		} else {
			add_next_index_null(val_of(&pair));
		}
		add_next_index_long(val_of(&pair), inside);
		arr_push(return_value, &pair);
	}
}

#define WALK(name, fn) \
	PHP_FUNCTION(name) \
	{ \
		zval *array; \
		if (zend_parse_parameters(ZEND_NUM_ARGS(), "a", &array) == FAILURE) { \
			RETURN_THROWS(); \
		} \
		fn(Z_ARRVAL_P(array), return_value); \
	}
WALK(walk_t_pairs, pairs)
WALK(walk_t_pairs_hand, pairs_hand)
WALK(walk_t_total, total)
WALK(walk_t_total_hand, total_hand)
WALK(walk_t_keyed, keyed)
WALK(walk_t_keyed_hand, keyed_hand)
WALK(walk_t_names, names)

// The array's count, and whether anybody counts it: PHP's empty array and a
// literal that opcache holds are everyone's, and their count is not written.
PHP_FUNCTION(walk_t_holders)
{
	zval *array;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "a", &array) == FAILURE) {
		RETURN_THROWS();
	}
	RETURN_LONG((zend_long)GC_REFCOUNT(Z_ARRVAL_P(array)));
}

PHP_FUNCTION(walk_t_counted)
{
	zval *array;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "a", &array) == FAILURE) {
		RETURN_THROWS();
	}
	RETURN_BOOL((GC_FLAGS(Z_ARRVAL_P(array)) & IS_ARRAY_IMMUTABLE) == 0);
}

// Every way out of a walk lets go of its count: its end, break, return and
// goto. What it counted, and for return how many more held the array inside
// the walk than before it, as a negative number.
PHP_FUNCTION(walk_t_out)
{
	zval *array, *item;
	zend_long how, seen = 0;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "al", &array, &how) == FAILURE) {
		RETURN_THROWS();
	}
	zend_long before = (zend_long)GC_REFCOUNT(Z_ARRVAL_P(array));
	EACH_VAL(Z_ARRVAL_P(array), item) {
		seen += Z_TYPE_P(item) != IS_UNDEF;
		if (how == 1) {
			break;
		}
		if (how == 2) {
			RETURN_LONG(before - (zend_long)GC_REFCOUNT(Z_ARRVAL_P(array)));
		}
		if (how == 3) {
			goto out;
		}
		if (how == 4) {
			continue;
		}
		seen += 10;
	}
out:
	RETURN_LONG(seen);
}

// What a walk is for: each element is made a string, which runs the
// __toString() of an object, and that code writes to the list that is being
// read. The list is reached through a reference, so the walk's count is the
// only one that keeps it as it was.
PHP_FUNCTION(walk_t_texts)
{
	zval *outer, *item;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "a", &outer) == FAILURE) {
		RETURN_THROWS();
	}
	zval *list = zend_hash_str_find(Z_ARRVAL_P(outer), ZEND_STRL("list"));
	if (list == NULL) {
		RETURN_NULL();
	}
	ZVAL_DEREF(list);
	if (Z_TYPE_P(list) != IS_ARRAY) {
		RETURN_NULL();
	}
	array_init(return_value);
	add_assoc_long(return_value, "holders", (zend_long)GC_REFCOUNT(Z_ARRVAL_P(list)));
	OWN_VAL(texts);
	array_init(val_of(&texts));
	EACH_VAL(Z_ARRVAL_P(list), item) {
		OWN_STR(text);
		str_new(&text, zval_try_get_string, item);
		if (str_of(&text) == NULL) {
			break; // it threw
		}
		OWN_VAL(one);
		val_set_str(&one, &text);
		arr_push(val_of(&texts), &one);
	}
	arr_put(return_value, "texts", &texts);
}

// A table of the file's own, walked while the body adds to it, takes from
// it and empties it: the walk ends, and no step reads what was freed.
PHP_FUNCTION(walk_t_table)
{
	zend_long how;
	bool named;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "lb", &how, &named) == FAILURE) {
		RETURN_THROWS();
	}
	int numbers[64];
	char name[8];
	HashTable *table = NULL;
	table_new(&table, 8, NULL);
	for (int i = 0; i < 64; i++) {
		numbers[i] = i;
	}
#define ENTRY(op, i, ...) \
	(named ? zend_hash_str_##op(table, name, (size_t)snprintf(name, sizeof(name), "k%d", (int)(i)) __VA_OPT__(,) __VA_ARGS__) \
	       : zend_hash_index_##op(table, (zend_ulong)(i) __VA_OPT__(,) __VA_ARGS__))
	for (int i = 0; i < 8; i++) {
		ENTRY(add_ptr, i, &numbers[i]);
	}
	zend_long steps = 0, sum = 0;
	int *n;
	EACH_PTR(table, n) {
		int at = *n;
		steps++;
		sum += at;
		if (how == 1 && steps == 1) {
			for (int i = 8; i < 64; i++) {
				ENTRY(add_ptr, i, &numbers[i]); // the table's memory moves
			}
		} else if (how == 2) {
			ENTRY(del, at);
		} else if (how == 3 && steps == 1) {
			zend_hash_clean(table);
		} else if (how == 4) {
			ENTRY(del, 8 - steps); // the last one that is left
		} else if (how == 5 && steps == 1) {
			ENTRY(del, at);
			ENTRY(add_ptr, 8, &numbers[8]); // a full table with a hole is packed again
		}
	}
#undef ENTRY
	array_init(return_value);
	add_next_index_long(return_value, steps);
	add_next_index_long(return_value, sum);
	add_next_index_long(return_value, zend_hash_num_elements(table));
	table_drop(&table);
}

// A table under numbers, walked with each number: every second element is
// taken out by its number as it is met, and the first step can add three
// times as many, which moves the table's memory. [steps, numbers that were
// not the element's, left].
PHP_FUNCTION(walk_t_numbers)
{
	zend_long apart;
	bool grows;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "lb", &apart, &grows) == FAILURE) {
		RETURN_THROWS();
	}
	int numbers[64];
	HashTable *table = NULL;
	table_new(&table, 8, NULL);
	for (int i = 0; i < 64; i++) {
		numbers[i] = i;
	}
	for (int i = 0; i < 16; i++) {
		zend_hash_index_add_ptr(table, (zend_ulong)(i * apart), &numbers[i]);
	}
	zend_long steps = 0, wrong = 0;
	zend_ulong h;
	const int *n;
	EACH_NUM_PTR(table, h, n) {
		steps++;
		wrong += h != (zend_ulong)(*n * apart);
		if (grows && steps == 1) {
			for (int i = 16; i < 64; i++) {
				zend_hash_index_add_ptr(table, (zend_ulong)(i * apart), &numbers[i]);
			}
		}
		if (*n % 2 == 1) {
			zend_hash_index_del(table, h);
		}
	}
	array_init(return_value);
	add_next_index_long(return_value, steps);
	add_next_index_long(return_value, wrong);
	add_next_index_long(return_value, zend_hash_num_elements(table));
	table_drop(&table);
}

// A table walked with each element's name. how 0: eight names and one
// number; 1: the same, and the first step adds seven times as many, which
// moves the table's memory; 2: numbers alone, in a row. [steps, the lengths
// of the names, elements with no name, names that were not the element's].
PHP_FUNCTION(walk_t_table_names)
{
	zend_long how;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "l", &how) == FAILURE) {
		RETURN_THROWS();
	}
	int numbers[64];
	char name[16];
	HashTable *table = NULL;
	table_new(&table, 8, NULL);
	for (int i = 0; i < 64; i++) {
		numbers[i] = i;
	}
	for (int i = 0; i < 8; i++) {
		if (how == 2) {
			zend_hash_index_add_ptr(table, (zend_ulong)i, &numbers[i]);
		} else {
			zend_hash_str_add_ptr(table, name, (size_t)snprintf(name, sizeof(name), "name-%d", i), &numbers[i]);
		}
	}
	if (how != 2) {
		zend_hash_index_add_ptr(table, 99, &numbers[0]);
	}
	zend_long steps = 0, lengths = 0, unnamed = 0, wrong = 0;
	const zend_string *key;
	const int *n;
	EACH_STR_KEY_PTR(table, key, n) {
		steps++;
		if (key == NULL) {
			unnamed++;
			continue;
		}
		lengths += (zend_long)ZSTR_LEN(key);
		wrong += ZEND_STRTOL(ZSTR_VAL(key) + 5, NULL, 10) != *n;
		if (how == 1 && steps == 1) {
			for (int i = 8; i < 64; i++) {
				zend_hash_str_add_ptr(table, name, (size_t)snprintf(name, sizeof(name), "name-%d", i), &numbers[i]);
			}
		}
	}
	array_init(return_value);
	add_next_index_long(return_value, steps);
	add_next_index_long(return_value, lengths);
	add_next_index_long(return_value, unnamed);
	add_next_index_long(return_value, wrong);
	table_drop(&table);
}

// The properties of an object, each with its name: a declared property is
// read where the object has it, and one with no value is passed.
PHP_FUNCTION(walk_t_props)
{
	zval *object;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "o", &object) == FAILURE) {
		RETURN_THROWS();
	}
	zend_ulong h;
	zend_string *key;
	zval *item;
	array_init(return_value);
	EACH_KEY_VAL_IND(Z_OBJPROP_P(object), h, key, item) {
		OWN_VAL(pair);
		array_init(val_of(&pair));
		if (key != NULL) {
			OWN_VAL(name);
			val_set_str_shared(&name, key);
			arr_push(val_of(&pair), &name);
		} else {
			add_next_index_long(val_of(&pair), (zend_long)h);
		}
		OWN_VAL(value);
		val_share(&value, item);
		arr_push(val_of(&pair), &value);
		arr_push(return_value, &pair);
	}
}

// What the walk of an object's properties is for: each value is made a
// string, which runs the __toString() of an object, and that code gives the
// walked object more properties. The walk ends at a value that reads "stop".
PHP_FUNCTION(walk_t_prop_texts)
{
	zval *object;
	if (zend_parse_parameters(ZEND_NUM_ARGS(), "o", &object) == FAILURE) {
		RETURN_THROWS();
	}
	zend_ulong h;
	zend_string *key;
	zval *item;
	array_init(return_value);
	EACH_KEY_VAL_IND(Z_OBJPROP_P(object), h, key, item) {
		OWN_STR(text);
		str_new(&text, zval_try_get_string, item);
		if (str_of(&text) == NULL || zend_string_equals_literal(str_of(&text), "stop")) {
			break;
		}
		OWN_VAL(one);
		val_set_str(&one, &text);
		arr_push(return_value, &one);
	}
}

ZEND_BEGIN_ARG_INFO_EX(one_arg, 0, 0, 1)
	ZEND_ARG_INFO(0, value)
ZEND_END_ARG_INFO()
ZEND_BEGIN_ARG_INFO_EX(two_args, 0, 0, 2)
	ZEND_ARG_INFO(0, first)
	ZEND_ARG_INFO(0, second)
ZEND_END_ARG_INFO()

static const zend_function_entry functions[] = {
	PHP_FE(walk_t_pairs, one_arg)
	PHP_FE(walk_t_pairs_hand, one_arg)
	PHP_FE(walk_t_total, one_arg)
	PHP_FE(walk_t_total_hand, one_arg)
	PHP_FE(walk_t_keyed, one_arg)
	PHP_FE(walk_t_keyed_hand, one_arg)
	PHP_FE(walk_t_names, one_arg)
	PHP_FE(walk_t_holders, one_arg)
	PHP_FE(walk_t_counted, one_arg)
	PHP_FE(walk_t_out, two_args)
	PHP_FE(walk_t_texts, one_arg)
	PHP_FE(walk_t_table, two_args)
	PHP_FE(walk_t_numbers, two_args)
	PHP_FE(walk_t_table_names, one_arg)
	PHP_FE(walk_t_props, one_arg)
	PHP_FE(walk_t_prop_texts, one_arg)
	PHP_FE_END
};

zend_module_entry walk_module_entry = {
	STANDARD_MODULE_HEADER, "walk", functions, NULL, NULL, NULL, NULL, NULL, "1", STANDARD_MODULE_PROPERTIES
};
ZEND_GET_MODULE(walk)
