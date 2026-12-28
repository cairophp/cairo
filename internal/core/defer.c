// Cairo\defer($fn, ...$args), as Go has defer: $fn runs when the function
// that the call is written in ends, however it ends. The compiler writes
//
//     ($calls ??= new \Cairo\Internal\Deferred())->defer($fn, ...$args)
//
// for the call, where $calls is a variable of that function which no code
// can name, and puts the body of the function into
//
//     try { ... } finally { \cairo_run_deferred($calls ?? null); }
//
// so the calls run after its return value is known and before its parameters
// and variables go. PHP runs no finally where a request that is stopped at
// its deadline is unwound, but the variables of a function go there too, and
// an object that goes runs its destructor: a Deferred runs its calls then.
// That is all that an arrow function and a hook of one expression have,
// which have no body to put into anything.
//
// PHP hands the syntax tree of every file to zend_ast_process before it
// compiles it, once for a file where opcache keeps the result: nothing is
// paid when a function runs that defers nothing.
//
// Only a call that is Cairo's is changed: its name is resolved by the rules
// that PHP resolves it with (the namespace, `use function`, `use`), so
// another defer() is left alone. What is not such a call (code outside every
// function, 'Cairo\defer' in a variable, defer(...)) is a call of the
// function that php/defer.php declares.

#include <stdio.h>
#include <string.h>
#include <strings.h>

#include <php.h>
#include <zend_ast.h>
#if PHP_VERSION_ID >= 80300
#include <zend_call_stack.h>
#endif
#include <zend_compile.h>
#include <zend_exceptions.h>
#include <zend_fibers.h>
#include <zend_language_scanner.h>

#include "defer.h"
#include "extension.h"
#include "own.h"

static void (*process_before)(zend_ast *ast);

// What the walk knows of the file at the place it has come to. Everything
// here points into the tree.
typedef struct {
	const zend_ast_list *statements;  // the file's, or those between a namespace's braces
	uint32_t from, to;                // among them, those that can be a `use` of the namespace so far
	const zend_string *ns;            // the namespace, or NULL
	uint32_t functions;               // how many functions the walk has entered
	bool defers;                      // whether the one it is in has deferred
} source;

// ---- names ------------------------------------------------------------------

// Whether first\rest is the name `want`, in any case. first can be NULL.
static bool spells(const char *want, const zend_string *first, const char *rest, size_t len)
{
	size_t at = 0;
	if (first != NULL && ZSTR_LEN(first) > 0) {
		at = ZSTR_LEN(first) + 1;
		if (strlen(want) <= at || want[at - 1] != '\\' || strncasecmp(want, ZSTR_VAL(first), at - 1) != 0) {
			return false;
		}
	}
	return strlen(want + at) == len && strncasecmp(want + at, rest, len) == 0;
}

static const zend_string *text_of_node(zend_ast *ast)
{
	return ast != NULL && ast->kind == ZEND_AST_ZVAL && Z_TYPE_P(zend_ast_get_zval(ast)) == IS_STRING
		? Z_STR_P(zend_ast_get_zval(ast)) : NULL;
}

// What the uses in one statement say of `alias`: 0 when they do not name
// it, 1 when it stands for `want`, -1 when it stands for something else.
static int use_says(zend_ast *use, uint32_t type, const char *alias, size_t len, const char *want)
{
	bool group = use->kind == ZEND_AST_GROUP_USE;
	const zend_string *prefix = group ? text_of_node(use->child[0]) : NULL;
	const zend_ast_list *names = zend_ast_get_list(group ? use->child[1] : use);
	for (uint32_t i = 0; i < names->children; i++) {
		zend_ast *one = names->child[i];
		const zend_string *name = text_of_node(one->child[0]), *as = text_of_node(one->child[1]);
		if ((use->attr != 0 ? use->attr : one->attr) != type || name == NULL) {
			continue;
		}
		const char *last = strrchr(ZSTR_VAL(name), '\\');
		last = as != NULL ? ZSTR_VAL(as) : last != NULL ? last + 1 : ZSTR_VAL(name);
		if (strlen(last) == len && strncasecmp(last, alias, len) == 0) {
			return spells(want, prefix, ZSTR_VAL(name), ZSTR_LEN(name)) ? 1 : -1;
		}
	}
	return 0;
}

// The same of every use of the namespace so far.
static int uses_say(const source *in, uint32_t type, const char *alias, size_t len, const char *want)
{
	for (uint32_t i = in->from; i < in->to; i++) {
		zend_ast *statement = in->statements->child[i];
		if (statement != NULL && (statement->kind == ZEND_AST_USE || statement->kind == ZEND_AST_GROUP_USE)) {
			int says = use_says(statement, type, alias, len, want);
			if (says != 0) {
				return says;
			}
		}
	}
	return 0;
}

// Whether the function that a call names is Cairo\defer
// (zend_resolve_function_name() in PHP's compiler).
static bool names_defer(const source *in, zend_ast *function)
{
	const zend_string *name = text_of_node(function);
	if (name == NULL) {
		return false;
	}
	const char *text = ZSTR_VAL(name);
	size_t len = ZSTR_LEN(name);
	if (function->attr == ZEND_NAME_FQ) {
		// A string that is called ('\Cairo\defer'()) can have the first one.
		size_t skip = len > 0 && text[0] == '\\';
		return spells("Cairo\\defer", NULL, text + skip, len - skip);
	}
	if (function->attr == ZEND_NAME_NOT_FQ) {
		const char *slash = memchr(text, '\\', len);
		int says = slash == NULL
			? uses_say(in, ZEND_SYMBOL_FUNCTION, text, len, "Cairo\\defer")
			: uses_say(in, ZEND_SYMBOL_CLASS, text, (size_t)(slash - text), "Cairo");
		if (says != 0) {
			return says > 0 && (slash == NULL || strcasecmp(slash + 1, "defer") == 0);
		}
	}
	return spells("Cairo\\defer", in->ns, text, len);
}

// ---- the tree ---------------------------------------------------------------

// A node that is a string.
static zend_ast *string_node(const char *text, size_t len, zend_ast_attr attr, uint32_t line)
{
	OWN_STR(copy);
	str_set(&copy, text, len);
	zval none;
	ZVAL_UNDEF(&none);
	zend_ast *node = zend_ast_create_zval_with_lineno(&none, line);
	val_set_str(zend_ast_get_zval(node), &copy);
	node->attr = attr;
	return node;
}

#define WORD(text) (text), sizeof(text) - 1

// The variable that keeps the calls of the function with that number.
static zend_ast *calls_node(uint32_t function, uint32_t line)
{
	// No code can write a name with a zero byte in it. The number is for an
	// arrow function, which takes the variables it names from the function
	// around it: that one's calls are not its own.
	char name[32];
	int len = snprintf(name, sizeof(name), "%cdeferred%u", 0, function);
	return zend_ast_create(ZEND_AST_VAR, string_node(name, (size_t)len, 0, line));
}

// Writes the call in *place as a call on that object.
static void keep_for_the_end(zend_ast **place, uint32_t function)
{
	zend_ast *call = *place;
	uint32_t line = zend_ast_get_lineno(call);
	zend_ast *args = call->child[1];
	call->child[1] = NULL;
	zend_ast *nothing = zend_ast_create_list(0, ZEND_AST_ARG_LIST);
	nothing->lineno = line;
	zend_ast *made = zend_ast_create(ZEND_AST_NEW, string_node(WORD("Cairo\\Internal\\Deferred"), ZEND_NAME_FQ, line), nothing);
	zend_ast *calls = zend_ast_create(ZEND_AST_ASSIGN_COALESCE, calls_node(function, line), made);
	*place = zend_ast_create(ZEND_AST_METHOD_CALL, calls, string_node(WORD("defer"), 0, line), args);
	(*place)->lineno = line;
	zend_ast_destroy(call);  // its name: the tree's memory is freed as one
}

// Puts the body of a function that defers into a try whose finally runs the
// calls, on the line where the function ends.
static void run_at_the_end(zend_ast **body, uint32_t function, uint32_t line)
{
	zend_ast *none = zend_ast_create(ZEND_AST_CONST, string_node(WORD("null"), ZEND_NAME_FQ, line));
	zend_ast *calls = zend_ast_create(ZEND_AST_COALESCE, calls_node(function, line), none);
	zend_ast *run = zend_ast_create(ZEND_AST_CALL, string_node(WORD("cairo_run_deferred"), ZEND_NAME_FQ, line),
		zend_ast_create_list(1, ZEND_AST_ARG_LIST, calls));
	zend_ast *whole = zend_ast_create(ZEND_AST_TRY, *body, zend_ast_create_list(0, ZEND_AST_CATCH_LIST),
		zend_ast_create_list(1, ZEND_AST_STMT_LIST, run));
	*body = zend_ast_create_list(1, ZEND_AST_STMT_LIST, whole);
}

static void walk(source *in, zend_ast **place, uint32_t function);

static void walk_all(source *in, zend_ast **children, uint32_t n, uint32_t function)
{
	for (uint32_t i = 0; i < n; i++) {
		walk(in, &children[i], function);
	}
}

// The nodes that PHP keeps in structs of their own. Most have no node below
// them; a function has a number of its own from here on, and what is in a
// class but in none of its functions is in no function.
static void walk_special(source *in, zend_ast *ast, uint32_t function)
{
	switch (ast->kind) {
		case ZEND_AST_FUNC_DECL:
		case ZEND_AST_CLOSURE:
		case ZEND_AST_METHOD:
		case ZEND_AST_ARROW_FUNC:
#if PHP_VERSION_ID >= 80400
		case ZEND_AST_PROPERTY_HOOK:
#endif
			function = ++in->functions;
			break;
		case ZEND_AST_CLASS:
			function = 0;
			break;
#if PHP_VERSION_ID >= 80600  // before, f(...) with nothing beside the dots
		case ZEND_AST_CALLABLE_CONVERT:
			walk(in, &((zend_ast_fcc *)ast)->args, function);
			return;
#endif
		default:
			return;
	}
	zend_ast_decl *decl = (zend_ast_decl *)ast;
	bool around = in->defers;
	in->defers = false;
	walk_all(in, decl->child, sizeof(decl->child) / sizeof(decl->child[0]), function);
	if (in->defers && decl->child[2] != NULL && decl->child[2]->kind == ZEND_AST_STMT_LIST) {
		run_at_the_end(&decl->child[2], function, decl->end_lineno);
	}
	in->defers = around;
}

// Whether the stack is used up: PHP's own compiler, which goes through the
// same tree right after this with more stack for a step, then refuses the
// file ("Maximum call stack size reached during compilation").
static bool too_deep(void)
{
#ifdef ZEND_CHECK_STACK_LIMIT
	return zend_call_stack_overflowed(EG(stack_limit));
#else
	return false;
#endif
}

// Goes through what is in *place, a part of the function with that number (0:
// of none).
static void walk(source *in, zend_ast **place, uint32_t function)
{
	zend_ast *ast = *place;
	if (ast == NULL || too_deep()) {
		return;
	}
	if (zend_ast_is_special(ast)) {
		walk_special(in, ast, function);
		return;
	}
	if (zend_ast_is_list(ast)) {
		zend_ast_list *list = zend_ast_get_list(ast);
		walk_all(in, list->child, list->children, function);
		return;
	}
	walk_all(in, ast->child, zend_ast_get_num_children(ast), function);
	// Not defer(...), which has no list of arguments and makes a closure of
	// the function.
	if (ast->kind == ZEND_AST_CALL && function != 0 && ast->child[1]->kind == ZEND_AST_ARG_LIST
		&& names_defer(in, ast->child[0])) {
		keep_for_the_end(place, function);
		in->defers = true;
	}
}

// The statements of a file, or those between the braces of a namespace.
static void walk_statements(source *in, zend_ast *ast)
{
	zend_ast_list *list = zend_ast_get_list(ast);
	in->statements = list;
	in->from = in->to = 0;
	for (uint32_t i = 0; i < list->children; i++) {
		zend_ast *statement = list->child[i];
		if (statement == NULL) {
			continue;
		}
		if (statement->kind == ZEND_AST_USE || statement->kind == ZEND_AST_GROUP_USE) {
			in->to = i + 1;
		} else if (statement->kind == ZEND_AST_NAMESPACE) {
			in->ns = text_of_node(statement->child[0]);
			in->from = in->to = i + 1;  // each namespace has its own uses
			if (statement->child[1] != NULL) {
				source inside = *in;
				walk_statements(&inside, statement->child[1]);
				in->functions = inside.functions;
			}
		} else {
			walk(in, &list->child[i], 0);
		}
	}
}

// Whether the text that PHP has just read has the word at all. A call of
// Cairo\defer under another name has it in its `use`.
static bool has_the_word(void)
{
	const unsigned char *at = LANG_SCNG(yy_start), *end = LANG_SCNG(yy_limit);
	if (at == NULL || end == NULL) {
		return true;
	}
	for (; end - at >= 5; at++) {
		if ((at[0] | 0x20) == 'd' && (at[2] | 0x20) == 'f' && strncasecmp((const char *)at, "defer", 5) == 0) {
			return true;
		}
	}
	return false;
}

static void process(zend_ast *ast)
{
	if (ast != NULL && ast->kind == ZEND_AST_STMT_LIST && has_the_word()) {
		source file = {0};
		walk_statements(&file, ast);
	}
	if (process_before != NULL) {
		process_before(ast);
	}
}

void cairo_defer_startup(void)
{
	process_before = zend_ast_process;
	zend_ast_process = process;
}

// ---- the end of the function ------------------------------------------------

// Takes the exception that a call left behind into *failure, with the one
// that was there as its previous.
static void take_failure(zval *failure)
{
	if (Z_TYPE_P(failure) == IS_OBJECT) {
		zend_exception_set_previous(EG(exception), Z_OBJ_P(failure));  // takes the count of it
	}
	ZVAL_OBJ_COPY(failure, EG(exception));
	zend_clear_exception();
}

static void log_failure(zval *failure)
{
	OWN_STR(text);
	str_set_from(&text, failure);
	OWN_TEXT(line);
	smart_str_appends(text_of(&line), "cairo: a deferred call failed while its request was stopped: ");
	smart_str_append(text_of(&line), str_of(&text));
	smart_str_0(text_of(&line));
	php_log_err(ZSTR_VAL(text_of(&line)->s));
}

// PHP before 8.4 lets no fiber switch while a destructor runs, because its
// collector calls destructors with its buffer half done, and a deferred call
// may wait. The block is a count of the thread, one for each destructor that
// is under way, and the one of a Deferred that went with its function guards
// nothing: it is lifted while the calls run. Every fiber that waits in one
// has lifted its own, so the count is right for the others meanwhile. It
// stays where PHP's collector or the end of the request runs the destructor
// (others still hold the object then: more than the three counts that one
// has which nobody holds, two of PHP's and its argument's here) and where the
// function itself runs under another destructor: there a wait is refused, as
// in any destructor. After a fatal error nobody puts it back, as if the error
// had come in the function.
static bool lift_block(const zend_object *deferred, const zend_execute_data *caller)
{
#if PHP_VERSION_ID < 80400
	if (caller == NULL || Z_TYPE(caller->This) != IS_OBJECT || Z_OBJ(caller->This) != deferred
		|| caller->func != deferred->ce->destructor || GC_REFCOUNT(deferred) != 3 || !zend_fiber_switch_blocked()) {
		return false;
	}
	zend_fiber_switch_unblock();
	if (!zend_fiber_switch_blocked()) {
		return true;
	}
	zend_fiber_switch_block();
#else
	(void)deferred, (void)caller;
#endif
	return false;
}

static void run_all(zval *calls)
{
	bool stopped = cairo_unwinding(), exits = false, ends = false;
	OWN_VAL(failure);
	for (uint32_t n = zend_hash_num_elements(Z_ARRVAL_P(calls)); n-- > 0;) {
		zval *place = zend_hash_index_find(Z_ARRVAL_P(calls), n);
		if (place == NULL) {
			continue;
		}
		OWN_VAL(call);
		val_move(&call, place);
		ZVAL_NULL(place);
		OWN_VAL(ret);
		call_user_function(NULL, NULL, val_of(&call), val_of(&ret), 0, NULL);
		if (EG(exception) == NULL) {
			continue;
		}
		if (zend_is_unwind_exit(EG(exception))) {
			exits = true;  // exit(), or the request was stopped in there: the others run first
			zend_clear_exception();
		} else if (zend_is_graceful_exit(EG(exception))) {
			ends = true;   // PHP closed the fiber while the call waited
			zend_clear_exception();
		} else {
			take_failure(val_of(&failure));
		}
	}
	if (Z_TYPE_P(val_of(&failure)) == IS_OBJECT) {
		if (stopped || exits || ends) {
			log_failure(val_of(&failure));  // nobody could catch it, and it would end the unwind
		} else {
			zval thrown;
			ZVAL_UNDEF(&thrown);
			val_move(&thrown, &failure);
			zend_throw_exception_object(&thrown);
			return;
		}
	}
	if (exits) {
		zend_throw_unwind_exit();
	} else if (ends) {
		zend_throw_graceful_exit();
	}
}

PHP_FUNCTION(cairo_run_deferred)
{
	zend_object *deferred;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_OBJ_OR_NULL(deferred)
	ZEND_PARSE_PARAMETERS_END();
	if (deferred == NULL) {
		return;  // the function ended before its first defer()
	}
	if (!zend_string_equals_literal(deferred->ce->name, "Cairo\\Internal\\Deferred")) {
		zend_argument_type_error(1, "must be what a function has deferred");
		RETURN_THROWS();
	}
	OWN_VAL(calls);
	val_move(&calls, OBJ_PROP_NUM(deferred, 0));  // the class has the one property
	ZVAL_EMPTY_ARRAY(OBJ_PROP_NUM(deferred, 0));
	SEPARATE_ARRAY(val_of(&calls));  // an array cast of the object can have it too
	GC_ADD_FLAGS(deferred, IS_OBJ_DESTRUCTOR_CALLED);  // it has nothing left to do
	bool lifted = lift_block(deferred, EX(prev_execute_data));
	run_all(val_of(&calls));
	if (lifted) {
		zend_fiber_switch_block();
	}
}
