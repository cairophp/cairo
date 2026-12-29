// The code of a program (`cairo run`) on the threads that answer its
// requests. PHP threads share no memory, and the program's file runs once,
// on a thread of its own: at its first serve() php/main_code.php packs what
// its handlers lead to, and every request thread loads the program's files
// without running them and makes the packed closures and objects of them.

#include <errno.h>
#include <string.h>

#include <php.h>
#include <php_ini.h>
#include <zend_closures.h>
#include <zend_compile.h>

#include "mainthread.h"
#include "maincode.h"
#include "wire.h"
#include "own.h"

// What cairo_code_put() keeps, in internal/wire's form. Written once, by the
// program's thread before the request threads start, and only read after.
static LIBC_MEM(char) kept;

static zend_op_array *(*compile_plain)(zend_file_handle *handle, int type);   // PHP's, or opcache's
static zend_op_array *compile_and_keep(zend_file_handle *handle, int type);

static void put_text(zval *array, const char *key, size_t len, zend_string *text)
{
	OWN_VAL(v);
	val_set_str_shared(&v, text);
	arr_put_key(array, key, len, &v);
}

// The settings that the thread's code changed (ini_set()), by name. Not
// session.save_handler where it is "user": that stands for a handler which
// session_set_save_handler() was given, and PHP takes it from nobody else.
static void changed_settings(zval *settings)
{
	array_init(settings);
	if (EG(modified_ini_directives) == NULL) {
		return;
	}
	zend_ini_entry *ini;
	EACH_PTR(EG(modified_ini_directives), ini) {
		bool handler = zend_string_equals_literal(ini->name, "session.save_handler") && ini->value != NULL
			&& zend_string_equals_literal_ci(ini->value, "user");
		if ((ini->modifiable & ZEND_INI_USER) != 0 && ini->value != NULL && !handler) {
			put_text(settings, ZSTR_VAL(ini->name), ZSTR_LEN(ini->name), ini->value);
		}
	}
}

// cairo_code_put(string $packed): void
// Keeps $packed for the request threads, with what the program set for its
// thread: its settings and its working directory. Those are read here and
// not from an argument, so no caller can have a thread set anything that
// ini_set() and chdir() did not (disable_functions can have both).
PHP_FUNCTION(cairo_code_put)
{
	zend_string *packed;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_STR(packed)
	ZEND_PARSE_PARAMETERS_END();
	if (!cairo_main_runs() || libc_mem_count(kept) > 0) {
		zend_throw_error(NULL, "cairo_code_put(): only a program's thread keeps its code, and once");
		return;
	}
	OWN_VAL(all);
	OWN_VAL(v);
	array_init(val_of(&all));
	put_text(val_of(&all), ZEND_STRL("packed"), packed);
	changed_settings(val_of(&v));
	arr_put(val_of(&all), "settings", &v);
	char directory[MAXPATHLEN];
	if (VCWD_GETCWD(directory, sizeof(directory)) != NULL) {
		OWN_STR(path);
		str_set(&path, directory, strlen(directory));
		arr_put_str(val_of(&all), "directory", &path);
	}
	OWN_TEXT(bytes);
	if (cairo_wire_encode(Z_ARRVAL_P(val_of(&all)), text_of(&bytes)) == FAILURE) {
		return;
	}
	if (!libc_mem_copy(kept, ZSTR_VAL(text_of(&bytes)->s), text_len(&bytes))) {
		zend_throw_error(NULL, "cairo: no memory for the program's code");
		return;
	}
	// No other PHP thread runs yet, and this one compiles nothing just now.
	compile_plain = zend_compile_file;
	zend_compile_file = compile_and_keep;
}

// cairo_code_get(): string
// What cairo_code_put() kept, once the thread has the program's settings and
// its working directory.
PHP_FUNCTION(cairo_code_get)
{
	ZEND_PARSE_PARAMETERS_NONE();
	OWN_VAL(all);
	if (libc_mem_count(kept) == 0
		|| cairo_wire_decode(libc_mem_of(kept), libc_mem_count(kept), val_of(&all)) == FAILURE) {
		zend_throw_error(NULL, "cairo_code_get(): no program has kept its code");
		return;
	}
	const HashTable *table = Z_ARRVAL_P(val_of(&all));
	zval *settings = zend_hash_str_find(table, ZEND_STRL("settings"));
	if (settings != NULL && Z_TYPE_P(settings) == IS_ARRAY) {
		zend_string *name;
		zval *value;
		EACH_STR_KEY_VAL(Z_ARRVAL_P(settings), name, value) {
			if (name != NULL && Z_TYPE_P(value) == IS_STRING) {
				zend_alter_ini_entry_ex(name, Z_STR_P(value), PHP_INI_USER, PHP_INI_STAGE_RUNTIME, 0);
			}
		}
	}
	zval *directory = zend_hash_str_find(table, ZEND_STRL("directory"));
	if (directory != NULL && Z_TYPE_P(directory) == IS_STRING && VCWD_CHDIR(Z_STRVAL_P(directory)) != 0) {
		php_error_docref(NULL, E_WARNING, "the program's directory %s: %s", Z_STRVAL_P(directory), strerror(errno));
	}
	zval *packed = zend_hash_str_find(table, ZEND_STRL("packed"));
	if (packed != NULL) {
		val_share(return_value, packed);
	}
}

// What tells a closure from the others of its file: where it stands, and the
// names of its arguments and of the variables it uses. Not its opcodes: they
// differ between a file that opcache optimized and one it did not take yet.
static zend_ulong mark(const zend_op_array *op)
{
	zend_ulong h = op->line_start * 31 + op->line_end;
	h = h * 1000003 + op->num_args;
	for (uint32_t i = 0; i < op->num_args; i++) {
		h = h * 1000003 + zend_string_hash_val(op->arg_info[i].name);
	}
	if (op->static_variables != NULL) {
		zend_string *name;
		zval *unused;
		EACH_STR_KEY_VAL(op->static_variables, name, unused) {
			(void)unused;
			h = h * 1000003 + zend_string_hash_val(name);
		}
	}
	return h;
}

// Whether the closure whose code is `code` is written in op, or in a function
// or closure inside it.
static bool holds(const zend_op_array *op, const zend_op *code)
{
	for (uint32_t i = 0; i < op->num_dynamic_func_defs; i++) {
		if (op->dynamic_func_defs[i]->opcodes == code || holds(op->dynamic_func_defs[i], code)) {
			return true;
		}
	}
	return false;
}

// The name of the function of this table that `closure` is written in, NULL
// when it is in none.
static zend_string *function_with(HashTable *functions, const zend_op_array *closure)
{
	zend_string *name, *found = NULL;
	const zend_function *f;
	EACH_STR_KEY_PTR(functions, name, f) {
		if (found == NULL && f->type == ZEND_USER_FUNCTION && zend_string_equals(f->op_array.filename, closure->filename)
			&& holds(&f->op_array, closure->opcodes)) {
			found = name;
		}
	}
	return found;
}

// Where `closure` is written, for a thread to look for it there and nowhere
// else: another closure of its line can look the same. In a function, in a
// method (the class has a name too then), or in none: at the top of its file.
static void put_place(zval *array, const zend_op_array *closure)
{
	OWN_VAL(function);
	OWN_VAL(class);
	ZVAL_NULL(val_of(&function));
	ZVAL_NULL(val_of(&class));
	zend_string *name = NULL;
	zend_class_entry *ce;
	EACH_PTR(EG(class_table), ce) {
		if (ce->type == ZEND_USER_CLASS && zend_string_equals(ce->info.user.filename, closure->filename)
			&& (name = function_with(&ce->function_table, closure)) != NULL) {
			val_set_str_shared(&class, ce->name);
			break;
		}
	}
	if (name != NULL || (name = function_with(EG(function_table), closure)) != NULL) {
		val_set_str_shared(&function, name);
	}
	arr_push(array, &function);
	arr_push(array, &class);
}

// cairo_code_of(Closure $closure): array{int, list<string>, ?string, ?string}
// Its mark, the names of the variables that it has by reference, and the
// function or the class that it is written in.
PHP_FUNCTION(cairo_code_of)
{
	zval *closure;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_OBJECT(closure)
	ZEND_PARSE_PARAMETERS_END();
	// Not Z_PARAM_OBJECT_OF_CLASS(), which takes a class's name to write:
	// Closure is final, so its objects are told by their class.
	if (Z_OBJCE_P(closure) != zend_ce_closure) {
		zend_wrong_parameter_class_error(1, "Closure", closure);
		RETURN_THROWS();
	}
	const zend_function *f = zend_get_closure_method_def(Z_OBJ_P(closure));
	array_init(return_value);
	OWN_VAL(references);
	array_init(val_of(&references));
	if (f->type != ZEND_USER_FUNCTION) {   // which no closure's text is
		add_next_index_long(return_value, 0);
		arr_push(return_value, &references);
		return;
	}
	add_next_index_long(return_value, (zend_long)mark(&f->op_array));
	HashTable *variables = ZEND_MAP_PTR_GET(f->op_array.static_variables_ptr);
	if (variables != NULL) {
		zend_string *name;
		zval *v;
		EACH_STR_KEY_VAL(variables, name, v) {
			if (name != NULL && Z_ISREF_P(v) && Z_REFCOUNT_P(v) > 1) {
				OWN_VAL(one);
				val_set_str_shared(&one, name);
				arr_push(val_of(&references), &one);
			}
		}
	}
	arr_push(return_value, &references);
	put_place(return_value, &f->op_array);
}

// The files that this thread loaded, each with its code, which the closures
// that are made of it are looked for in.
REQUEST_PTR(HashTable *, files);
// Whether the files that the thread runs now are among them (Composer's run on
// every thread): PHP ends a file's code once it has run.
REQUEST_FLAG(keeps);

void cairo_code_end(zend_op_array *op)
{
	zend_destroy_static_vars(op);
	destroy_op_array(op);
}

static void code_gone(zval *z)
{
	zend_op_array *op = Z_PTR_P(z);
	cairo_code_end(op);
	mem_drop(op);
}

void cairo_code_shutdown(void)
{
	if (files == NULL) {
		return;
	}
	if (CG(unclean_shutdown)) {
		request_forget(files);   // PHP drops the request's memory as it is
	} else {
		table_drop(&files);
	}
}

static void keep(zend_string *file, zend_op_array *op)
{
	if (files == NULL) {
		table_new(&files, 8, code_gone);
	}
	zend_hash_update_ptr(files, file, op);
}

// Every file that a program's process compiles, or has of opcache, comes by
// here once cairo_code_put() has run.
static zend_op_array *compile_and_keep(zend_file_handle *handle, int type)
{
	zend_op_array *op = compile_plain(handle, type);
	if (keeps && op != NULL && op->filename != NULL) {
		OWN_MEM(zend_op_array, code);
		mem_new(code, 1);
		mem_at(code, 0) = *op;   // the file's own code, counted once more
		function_add_ref((zend_function *)&mem_at(code, 0));
		keep(op->filename, mem_give(code));
	}
	return op;
}

// cairo_code_keep(bool $keep): void
// Whether the closures of the files that this thread runs from now on are
// found by cairo_code_closure().
PHP_FUNCTION(cairo_code_keep)
{
	bool keep;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_BOOL(keep)
	ZEND_PARSE_PARAMETERS_END();
	keeps = keep;
}

// The line that the program had $name of this file at, 0 when it had none.
static zend_long line_of(const HashTable *lines, zend_string *name)
{
	const zval *line = zend_hash_find(lines, name);
	return line != NULL && Z_TYPE_P(line) == IS_LONG ? Z_LVAL_P(line) : 0;
}

// Declares what PHP declares only when the code gets there: a class whose
// parent was not known while the file was compiled, and a class or a
// function inside an if. Only where the program declared it: at the line it
// has it from. A class that a function declares is not looked for.
static void declare_late(const zend_op_array *op, const HashTable *classes, const HashTable *functions)
{
	for (uint32_t i = 0; i < op->last && EG(exception) == NULL; i++) {
		zend_op *o = &op->opcodes[i];
		if (o->opcode == ZEND_DECLARE_CLASS || o->opcode == ZEND_DECLARE_CLASS_DELAYED) {
			zval *name = RT_CONSTANT(o, o->op1);   // and behind it the name it waits under
			const zend_class_entry *ce = zend_hash_find_ptr(EG(class_table), Z_STR_P(name + 1));
			if (ce != NULL && line_of(classes, Z_STR_P(name)) == (zend_long)ce->info.user.line_start) {
				do_bind_class(name, o->op2_type == IS_CONST ? Z_STR_P(RT_CONSTANT(o, o->op2)) : NULL);
			}
		} else if (o->opcode == ZEND_DECLARE_FUNCTION && o->op2.num < op->num_dynamic_func_defs) {
			zval *name = RT_CONSTANT(o, o->op1);
			zend_op_array *f = op->dynamic_func_defs[o->op2.num];
			if (line_of(functions, Z_STR_P(name)) == (zend_long)f->line_start && !zend_hash_exists(EG(function_table), Z_STR_P(name))) {
				do_bind_function((zend_function *)f, name);
			}
		}
	}
}

// cairo_code_load(string $file, array $classes, array $functions): bool
// The classes and functions of $file are there after it, and no code of it
// ran. $classes and $functions are what the program declared, by the name in
// small letters, with the line it stands at. False when PHP could not
// compile the file.
PHP_FUNCTION(cairo_code_load)
{
	zend_string *file;
	HashTable *classes, *functions;
	ZEND_PARSE_PARAMETERS_START(3, 3)
		Z_PARAM_PATH_STR(file)
		Z_PARAM_ARRAY_HT(classes)
		Z_PARAM_ARRAY_HT(functions)
	ZEND_PARSE_PARAMETERS_END();
	if (files != NULL && zend_hash_exists(files, file)) {
		RETURN_TRUE;
	}
	zend_file_handle handle;
	zend_stream_init_filename_ex(&handle, file);
	bool skips = CG(skip_shebang), kept_runs = keeps;
	CG(skip_shebang) = 1;
	keeps = false;   // it is kept here
	OWN_MEM(zend_op_array, op);
	mem_made(op, zend_compile_file, &handle, ZEND_REQUIRE);
	keeps = kept_runs;
	CG(skip_shebang) = skips;
	zend_destroy_file_handle(&handle);
	if (mem_count(op) == 0) {
		RETURN_FALSE;
	}
	zend_op_array *code = mem_give(op);
	keep(file, code);
	zend_hash_add_empty_element(&EG(included_files), file);
	declare_late(code, classes, functions);
	RETURN_BOOL(EG(exception) == NULL);
}

// Finds the closure with this mark in op, and in what is inside it.
static void look(const zend_op_array *op, zend_ulong want, zend_function **found)
{
	for (uint32_t i = 0; i < op->num_dynamic_func_defs; i++) {
		zend_op_array *def = op->dynamic_func_defs[i];
		if ((def->fn_flags & ZEND_ACC_CLOSURE) != 0 && mark(def) == want) {
			if (*found != NULL && *found != (zend_function *)def) {
				zend_throw_error(NULL, "%s:%u has two closures that look the same: put each on a line of its own", ZSTR_VAL(def->filename), def->line_start);
				return;
			}
			*found = (zend_function *)def;
		}
		look(def, want, found);
	}
}

// cairo_code_closure(string $file, int $mark, ?string $function, ?string $class, ?string $scope, ?object $self): ?Closure
// The closure of $file that has this mark, with none of the variables it
// uses: the one that is written in $function, which is a method where there
// is a $class, or with neither at the top of the file. Null when there is none.
PHP_FUNCTION(cairo_code_closure)
{
	zend_string *file, *function = NULL;
	zend_long want;
	zend_class_entry *class = NULL, *scope = NULL;
	zval *self = NULL;
	ZEND_PARSE_PARAMETERS_START(6, 6)
		Z_PARAM_STR(file)
		Z_PARAM_LONG(want)
		Z_PARAM_STR_OR_NULL(function)
		Z_PARAM_CLASS_OR_NULL(class)
		Z_PARAM_CLASS_OR_NULL(scope)
		Z_PARAM_OBJECT_OR_NULL(self)
	ZEND_PARSE_PARAMETERS_END();
	zend_function *found = NULL;
	const HashTable *functions = class != NULL ? &class->function_table : EG(function_table);
	const zend_function *f = function == NULL ? NULL : zend_hash_find_ptr(functions, function);
	// A function that a closure of the file declared is not there: its code is, in the file's.
	const zend_op_array *code = f != NULL && f->type == ZEND_USER_FUNCTION ? &f->op_array
		: files != NULL ? zend_hash_find_ptr(files, file) : NULL;
	if (code != NULL) {
		look(code, (zend_ulong)want, &found);
	}
	if (found != NULL && EG(exception) == NULL) {
		zend_class_entry *called = self != NULL ? Z_OBJCE_P(self) : scope;
#if PHP_VERSION_ID >= 80600
		zend_create_closure(return_value, found, scope, called, self != NULL ? Z_OBJ_P(self) : NULL);
#else
		zend_create_closure(return_value, found, scope, called, self);
#endif
	}
}

// cairo_code_variables(Closure $closure, array $variables): void
// Gives a closure of cairo_code_closure() the variables it uses, by name: in
// a call of its own, because one of them can lead back to the closure.
PHP_FUNCTION(cairo_code_variables)
{
	zval *closure;
	HashTable *variables;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_OBJECT(closure)
		Z_PARAM_ARRAY_HT(variables)
	ZEND_PARSE_PARAMETERS_END();
	if (Z_OBJCE_P(closure) != zend_ce_closure) {
		zend_wrong_parameter_class_error(1, "Closure", closure);
		RETURN_THROWS();
	}
	const zend_function *f = zend_get_closure_method_def(Z_OBJ_P(closure));
	HashTable *own = f->type == ZEND_USER_FUNCTION ? ZEND_MAP_PTR_GET(f->op_array.static_variables_ptr) : NULL;
	if (own == NULL) {
		return;
	}
	zend_string *name;
	zval *v;
	EACH_STR_KEY_VAL(variables, name, v) {
		if (name != NULL && zend_hash_exists(own, name)) {
			ZVAL_DEREF(v);
			zval copy;
			ZVAL_UNDEF(&copy);
			val_share(&copy, v);
			zend_hash_update(own, name, &copy);
		}
	}
}

// cairo_error_handler(): ?array{callable, int}
// The error handler that set_error_handler() set last, and the levels it is
// for, which no function of PHP's tells.
PHP_FUNCTION(cairo_error_handler)
{
	ZEND_PARSE_PARAMETERS_NONE();
	if (Z_TYPE(EG(user_error_handler)) == IS_UNDEF) {
		return;
	}
	array_init(return_value);
	OWN_VAL(handler);
	val_share(val_of(&handler), &EG(user_error_handler));
	arr_push(return_value, &handler);
	add_next_index_long(return_value, EG(user_error_handler_error_reporting));
}
