// The first use of a request's superglobals. See superglobals.h.

#include <string.h>

#include <php.h>
#include <zend_ast.h>
#include <zend_compile.h>
#include <zend_language_scanner.h>
#include <zend_system_id.h>

#include "fiber_request.h"
#include "superglobals.h"
#include "syntax_tree.h"
#include "own.h"

// unsafe: PHP makes a string for its caller (zend_ast.c: smart_str_extract).
MAKES_STR(zend_ast_export);

static void (*process_before)(zend_ast *ast);
static zend_auto_global_callback builds[CAIRO_SUPERGLOBALS];   // PHP's own; set at module startup

REQUEST_FLAG(watched);

// Which superglobal of a request has this name, or -1.
static int superglobal(const zend_string *name)
{
	if (name == NULL || ZSTR_LEN(name) < 4 || ZSTR_VAL(name)[0] != '_') {
		return -1;
	}
	for (int i = 0; i < CAIRO_SUPERGLOBALS; i++) {
		if (zend_string_equals_cstr(name, cairo_superglobal_names[i], strlen(cairo_superglobal_names[i]))) {
			return i;
		}
	}
	return -1;
}

// ---- the tree ---------------------------------------------------------------

#define WORD(text) (text), sizeof(text) - 1

// \cairo_superglobal($key), or with no key.
static zend_ast *asks(zend_ast *key, uint32_t line)
{
	zend_ast *args = key != NULL ? zend_ast_create_list(1, ZEND_AST_ARG_LIST, key) : zend_ast_create_list(0, ZEND_AST_ARG_LIST);
	zend_ast *call = zend_ast_create(ZEND_AST_CALL, cairo_ast_string(WORD("cairo_superglobal"), ZEND_NAME_FQ, line), args);
	args->lineno = call->lineno = line;
	return call;
}

static bool is_globals(zend_ast *ast)
{
	const zend_string *name = ast != NULL && ast->kind == ZEND_AST_VAR ? cairo_ast_text(ast->child[0]) : NULL;
	return name != NULL && zend_string_equals_literal(name, "GLOBALS");
}

// $_GET is $GLOBALS[\cairo_superglobal('_GET')].
static void ask_for_name(zend_ast **place, int which)
{
	uint32_t line = zend_ast_get_lineno(*place);
	const char *name = cairo_superglobal_names[which];
	if (!watched) {
		// As PHP's compiler does for the node that was here: PHP builds
		// $_SERVER and $_REQUEST for the code that names them.
		zend_is_auto_global_str(name, strlen(name));
	}
	zend_ast *globals = zend_ast_create(ZEND_AST_VAR, cairo_ast_string(WORD("GLOBALS"), 0, line));
	zend_ast *was = *place;
	*place = zend_ast_create(ZEND_AST_DIM, globals, asks(cairo_ast_string(name, strlen(name), 0, line), line));
	(*place)->lineno = line;
	zend_ast_destroy(was);
}

// Whether $GLOBALS as a whole, as child i of ast, is something else than
// read: PHP refuses to compile most of these and says why.
static bool not_read(const zend_ast *ast, uint32_t i)
{
	switch (ast->kind) {
		case ZEND_AST_ISSET:
		case ZEND_AST_EMPTY:
		case ZEND_AST_UNSET:
		case ZEND_AST_REF:
		case ZEND_AST_ASSIGN_REF:
			return true;
		case ZEND_AST_ASSIGN:
		case ZEND_AST_ASSIGN_OP:
		case ZEND_AST_ASSIGN_COALESCE:
		case ZEND_AST_PRE_INC:
		case ZEND_AST_PRE_DEC:
		case ZEND_AST_POST_INC:
		case ZEND_AST_POST_DEC:
			return i == 0;
		case ZEND_AST_ARRAY_ELEM:
			return i == 0 && ast->attr != 0;
		case ZEND_AST_FOREACH:
			return i != 0 || (ast->child[1] != NULL && ast->child[1]->kind == ZEND_AST_REF);
		default:
			return false;
	}
}

// PHP's compiler gives assert() the text of what it asserts, as the message
// of its failure (zend_compile_assert()). It would write what is put in the
// place of a superglobal there, so the text is taken before.
static void keep_text_of_assert(zend_ast *call)
{
	const zend_string *name = cairo_ast_text(call->child[0]);
	zend_ast *list = call->child[1];
	if (name == NULL || list->kind != ZEND_AST_ARG_LIST || zend_ast_get_list(list)->children != 1) {
		return;
	}
	size_t skip = ZSTR_VAL(name)[0] == '\\';
	if (!zend_string_equals_literal_ci(name, "assert") && !(skip && zend_string_equals_literal_ci(name, "\\assert"))) {
		return;
	}
	zend_ast *what = zend_ast_get_list(list)->child[0];
	uint32_t line = zend_ast_get_lineno(list);
	OWN_STR(text);
	str_new(&text, zend_ast_export, "assert(", what, ")");
	zend_ast *arg = cairo_ast_string(ZSTR_VAL(str_of(&text)), ZSTR_LEN(str_of(&text)), 0, line);
	if (what->kind == ZEND_AST_NAMED_ARG) {
		arg = zend_ast_create(ZEND_AST_NAMED_ARG, cairo_ast_string(WORD("description"), 0, line), arg);
	}
	call->child[1] = zend_ast_list_add(list, arg);
}

static void walk(zend_ast **place, bool read);

static void walk_children(zend_ast *ast)
{
	zend_ast **children;
	uint32_t n = cairo_ast_children(ast, &children);
	for (uint32_t i = 0; i < n; i++) {
		walk(&children[i], !not_read(ast, i));
	}
}

// $GLOBALS[...]: a key that is a literal is asked for only when it is one of
// the superglobals.
static void walk_globals_key(zend_ast *dim)
{
	zend_ast *key = dim->child[1];
	if (key == NULL) {
		return;   // $GLOBALS[], which PHP refuses
	}
	walk(&dim->child[1], true);
	key = dim->child[1];
	if (key->kind != ZEND_AST_ZVAL || superglobal(cairo_ast_text(key)) >= 0) {
		dim->child[1] = asks(key, zend_ast_get_lineno(key));
	}
}

// read: whether what is in *place is read there, should it be $GLOBALS.
static void walk(zend_ast **place, bool read)
{
	zend_ast *ast = *place;
	if (ast == NULL || ast->kind == ZEND_AST_ZVAL || cairo_ast_too_deep()) {
		return;
	}
	if (ast->kind == ZEND_AST_DIM && is_globals(ast->child[0])) {
		walk_globals_key(ast);
		return;
	}
	if (ast->kind == ZEND_AST_VAR && ast->child[0]->kind == ZEND_AST_ZVAL) {
		int which = superglobal(cairo_ast_text(ast->child[0]));
		if (which >= 0) {
			ask_for_name(place, which);
		} else if (read && is_globals(ast)) {
			uint32_t line = zend_ast_get_lineno(ast);
			*place = zend_ast_create(ZEND_AST_CONDITIONAL, asks(NULL, line), NULL, ast);
			(*place)->lineno = line;
		}
		return;
	}
	if (ast->kind == ZEND_AST_GLOBAL && ast->child[0]->kind == ZEND_AST_VAR) {
		walk_children(ast->child[0]);   // `global $_GET` is PHP's to refuse
		return;
	}
	if (ast->kind == ZEND_AST_CALL) {
		keep_text_of_assert(ast);
	}
	walk_children(ast);
}

// Whether the text that PHP has just read names one of them at all.
static bool has_a_name(void)
{
	const char *at = (const char *)LANG_SCNG(yy_start), *end = (const char *)LANG_SCNG(yy_limit);
	if (at == NULL || end == NULL) {
		return true;
	}
	for (; end - at >= 4; at++) {
		if (*at == 'G' && end - at >= 7 && memcmp(at, "GLOBALS", 7) == 0) {
			return true;
		}
		if (*at != '_' || at[1] < 'A' || at[1] > 'Z') {
			continue;
		}
		for (int i = 0; i < CAIRO_SUPERGLOBALS; i++) {
			size_t len = strlen(cairo_superglobal_names[i]);
			if ((size_t)(end - at) >= len && memcmp(at, cairo_superglobal_names[i], len) == 0) {
				return true;
			}
		}
	}
	return false;
}

static void process(zend_ast *ast)
{
	if (ast != NULL && has_a_name()) {
		walk(&ast, false);   // the root is a list of statements, which stays where it is
	}
	if (process_before != NULL) {
		process_before(ast);
	}
}

// ---- the first use ----------------------------------------------------------

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_superglobal, 0, 0, 0)
	ZEND_ARG_INFO(0, key)
ZEND_END_ARG_INFO()

// cairo_superglobal(mixed $key = null): mixed returns $key, a key of
// $GLOBALS that the running code is about to use: when that is one of the
// request's superglobals they are there from now on. With no key all of
// $GLOBALS is about to be read.
static PHP_FUNCTION(cairo_superglobal)
{
	zval *key = NULL;
	ZEND_PARSE_PARAMETERS_START(0, 1)
		Z_PARAM_OPTIONAL
		Z_PARAM_ZVAL(key)
	ZEND_PARSE_PARAMETERS_END();
	if (UNEXPECTED(cairo_request_waits_for_use())
		&& (key == NULL || (Z_TYPE_P(key) == IS_STRING && superglobal(Z_STR_P(key)) >= 0))) {
		cairo_request_superglobals();
		if (UNEXPECTED(EG(exception) != NULL)) {
			RETURN_THROWS();
		}
	}
	if (key != NULL) {
		val_share(return_value, key);
	}
}

// In the place of the function with which PHP makes a superglobal: PHP calls
// it when the superglobal is asked for by name, for as long as it is armed.
static bool asked_for(zend_string *name)
{
	if (!watched) {
		int which = superglobal(name);
		return which >= 0 && builds[which](name);
	}
	cairo_request_superglobals();
	return true;   // it stays armed: the next request has not been asked for its own
}

void cairo_superglobals_watch(void)
{
	if (EXPECTED(watched)) {
		return;
	}
	for (int i = 0; i < CAIRO_SUPERGLOBALS; i++) {
		const char *name = cairo_superglobal_names[i];
		zend_is_auto_global_str(name, strlen(name));   // the thread's own is there first
		zend_auto_global *global = zend_hash_str_find_ptr(CG(auto_globals), name, strlen(name));
		if (global != NULL) {
			global->armed = true;
		}
	}
	watched = true;
}

static const zend_function_entry functions[] = {
	PHP_FE(cairo_superglobal, arginfo_cairo_superglobal)
	PHP_FE_END
};

static void startup(void)
{
	if (strcmp(sapi_module.name, "cli") == 0) {
		return;   // a script of the command line has PHP's own, and no request
	}
	for (int i = 0; i < CAIRO_SUPERGLOBALS; i++) {
		const char *name = cairo_superglobal_names[i];
		zend_auto_global *global = zend_hash_str_find_ptr(CG(auto_globals), name, strlen(name));
		if (global == NULL || global->auto_global_callback == NULL) {
			continue;
		}
		builds[i] = global->auto_global_callback;
		global->auto_global_callback = asked_for;
	}
	// A cache of compiled files that another binary left (opcache.file_cache)
	// has $_GET as PHP compiles it.
	zend_add_system_entropy("cairo", "superglobals", "1", 1);
	process_before = zend_ast_process;
	zend_ast_process = process;
}

const cairo_extension cairo_superglobals = {.startup = startup, .functions = functions};
