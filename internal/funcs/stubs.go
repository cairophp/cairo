package funcs

import (
	"sort"
	"strings"
)

// Stubs returns the PHP functions of all as PHP would declare them, for
// IDEs and static analysers: a file for each namespace, in the folder
// that PSR-4 has for it (Native/Geo/functions.php), by its path with
// forward slashes. Nothing loads them: the functions are in the binary.
func Stubs(all []Func) map[string]string {
	byNamespace := map[string][]Func{}
	for _, f := range all {
		ns, _ := splitName(f.Name)
		byNamespace[ns] = append(byNamespace[ns], f)
	}
	files := map[string]string{}
	for ns, fs := range byNamespace {
		sort.Slice(fs, func(i, j int) bool { return fs[i].Name < fs[j].Name })
		var b strings.Builder
		b.WriteString(stubHead + "namespace " + ns + ";\n")
		for _, f := range fs {
			b.WriteString("\n" + stub(f))
		}
		files[strings.ReplaceAll(ns, `\`, "/")+"/functions.php"] = b.String()
	}
	return files
}

const stubHead = `<?php

// Written by ` + "`cairo funcs --stubs`" + `: the native functions of the binary as
// PHP has them, for IDEs and static analysers. The functions themselves
// are in the binary: never include this file.

declare(strict_types=1);

`

// Signature is f's own PHP function with its parameters, as a call names
// them: Native\Geo\distance($from, $to).
func Signature(f Func) string {
	names := []string{"$args"}
	if f.Params != nil {
		names = names[:0]
		for _, p := range f.Params {
			names = append(names, "$"+p.Name)
		}
	}
	return PHPName(f.Name) + "(" + strings.Join(names, ", ") + ")"
}

// splitName is the namespace and the name of f's PHP function.
func splitName(name string) (ns, function string) {
	php := PHPName(name)
	at := strings.LastIndexByte(php, '\\')
	return php[:at], php[at+1:]
}

// stub is one function's declaration with its docblock.
func stub(f Func) string {
	_, name := splitName(f.Name)
	if reserved[strings.ToLower(name)] {
		// PHP calls it by its qualified name and cannot declare it.
		return "// " + f.Name + " is \\" + PHPName(f.Name) + "(): PHP declares no function named by a word of its own,\n" +
			"// so it has no stub. Call it by that full name.\n"
	}
	where := "It runs on the calling thread."
	if !f.Quick {
		where = "The calling fiber is suspended while it runs."
	}
	var doc, params []string
	if f.Params == nil {
		doc = append(doc, "@param array<int|string, mixed> $args")
		params = append(params, "array $args = []")
	}
	// A type gets a line only where PHP's tools learn more from it than
	// from the declaration.
	for _, p := range f.Params {
		null := p.Null || p.Optional
		declared := phpDeclared(p.Kind, null, false)
		if t := docType(p.Doc, declared, null); t != declared && "?"+strings.TrimSuffix(t, "|null") != declared {
			doc = append(doc, "@param "+t+" $"+p.Name)
		}
		param := declared + " $" + p.Name
		if p.Optional {
			param += " = null"
		}
		params = append(params, param)
	}
	result := phpDeclared(f.Result, f.ResultNull, true)
	if t := docType(f.ResultDoc, result, f.ResultNull); t != result && "?"+strings.TrimSuffix(t, "|null") != result {
		doc = append(doc, "@return "+t)
	}
	doc = append(doc, `@throws \Cairo\NativeException when the function fails`)
	return "/**\n * The native function " + f.Name + ". " + where + "\n *\n * " + strings.Join(doc, "\n * ") + "\n */\n" +
		"function " + name + "(" + strings.Join(params, ", ") + "): " + result + "\n{\n}\n"
}

// phpDeclared is the type PHP itself has for a parameter or a result of
// kind k: what the function made at startup is declared with.
func phpDeclared(k Kind, null, result bool) string {
	t := "mixed"
	switch k {
	case Bool:
		t = "bool"
	case Int:
		t = "int"
	case Float:
		t = "float"
	case String:
		t = "string"
	case Array:
		if result {
			t = "array"
		} else if null {
			return "array|object|null"
		} else {
			return "array|object"
		}
	default:
		return t
	}
	if null {
		return "?" + t
	}
	return t
}

// docType is the type for PHP's tools: doc where a language's side gave
// one, with null where the value may be null.
func docType(doc, declared string, null bool) string {
	if doc == "" {
		return declared
	}
	if null && doc != "mixed" && !strings.HasSuffix(doc, "|null") {
		return doc + "|null"
	}
	return doc
}

// reserved has the words PHP keeps for itself: no function can be
// declared under one, though one is called by its qualified name.
var reserved = map[string]bool{}

func init() {
	for _, word := range strings.Fields(`abstract and array as break callable case catch class clone const continue
		declare default die do echo else elseif empty enddeclare endfor endforeach endif endswitch endwhile eval exit
		extends final finally fn for foreach function global goto if implements include include_once instanceof
		insteadof interface isset list match namespace new or print private protected public readonly require
		require_once return static switch throw trait try unset use var while xor yield __halt_compiler`) {
		reserved[word] = true
	}
}
