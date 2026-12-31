#ifndef CAIRO_SYNTAX_TREE_H
#define CAIRO_SYNTAX_TREE_H

#include <php.h>
#include <zend_ast.h>

// The syntax tree of a file, which PHP hands to zend_ast_process before it
// compiles it, for the code that writes something else in the place of a
// node (defer.c, internal/sapi/superglobals.c).

// The places of the nodes below ast, whatever kind of node it is, and how
// many they are; a place can hold NULL. A new PHP is read for a node with a
// struct of its own before a release says it is supported.
uint32_t cairo_ast_children(zend_ast *ast, zend_ast ***places);

// Whether the stack is used up: PHP's own compiler, which goes through the
// same tree right after this with more stack for a step, then refuses the
// file ("Maximum call stack size reached during compilation").
bool cairo_ast_too_deep(void);

// A new node that is a string (a name: attr says how it is written).
zend_ast *cairo_ast_string(const char *text, size_t len, zend_ast_attr attr, uint32_t line);

// The text of a node that is a string, or NULL.
const zend_string *cairo_ast_text(zend_ast *ast);

#endif
