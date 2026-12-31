// The syntax tree of a file. See syntax_tree.h.

#include <php.h>
#include <zend_ast.h>
#if PHP_VERSION_ID >= 80300
#include <zend_call_stack.h>
#endif
#include <zend_compile.h>

#include "syntax_tree.h"
#include "own.h"

// The nodes that PHP keeps in structs of their own. Most have no node below
// them.
static uint32_t special_children(zend_ast *ast, zend_ast ***places)
{
	switch (ast->kind) {
		case ZEND_AST_FUNC_DECL:
		case ZEND_AST_CLOSURE:
		case ZEND_AST_METHOD:
		case ZEND_AST_ARROW_FUNC:
		case ZEND_AST_CLASS:
#if PHP_VERSION_ID >= 80400
		case ZEND_AST_PROPERTY_HOOK:
#endif
		{
			zend_ast_decl *decl = (zend_ast_decl *)ast;
			*places = decl->child;
			return sizeof(decl->child) / sizeof(decl->child[0]);
		}
#if PHP_VERSION_ID >= 80600  // before, f(...) with nothing beside the dots
		case ZEND_AST_CALLABLE_CONVERT:
			*places = &((zend_ast_fcc *)ast)->args;
			return 1;
#endif
		default:
			*places = NULL;
			return 0;
	}
}

uint32_t cairo_ast_children(zend_ast *ast, zend_ast ***places)
{
	if (zend_ast_is_special(ast)) {
		return special_children(ast, places);
	}
	if (zend_ast_is_list(ast)) {
		zend_ast_list *list = zend_ast_get_list(ast);
		*places = list->child;
		return list->children;
	}
	*places = ast->child;
	return zend_ast_get_num_children(ast);
}

bool cairo_ast_too_deep(void)
{
#ifdef ZEND_CHECK_STACK_LIMIT
	return zend_call_stack_overflowed(EG(stack_limit));
#else
	return false;
#endif
}

zend_ast *cairo_ast_string(const char *text, size_t len, zend_ast_attr attr, uint32_t line)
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

const zend_string *cairo_ast_text(zend_ast *ast)
{
	return ast != NULL && ast->kind == ZEND_AST_ZVAL && Z_TYPE_P(zend_ast_get_zval(ast)) == IS_STRING
		? Z_STR_P(zend_ast_get_zval(ast)) : NULL;
}
