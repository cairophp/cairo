package codegen

import (
	"bytes"
	"fmt"
	"strings"
	"unicode"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
)

// phpNamespace is option php_namespace, or the package in StudlyCase
// (foo.bar_baz -> Foo\BarBaz).
func phpNamespace(fd protoreflect.FileDescriptor) string {
	if o, ok := fd.Options().(*descriptorpb.FileOptions); ok && o.GetPhpNamespace() != "" {
		return o.GetPhpNamespace()
	}
	var parts []string
	for _, p := range strings.Split(string(fd.Package()), ".") {
		if p != "" {
			parts = append(parts, safeName(studly(p)))
		}
	}
	return strings.Join(parts, `\`)
}

// checkNamespaces refuses an option php_namespace, of fd or of a file it
// imports, that is no PHP namespace. It is a free string in the .proto file,
// and it is written as it is: in the namespace statement, in the name of
// every type, and as the directory of the generated files.
func checkNamespaces(fd protoreflect.FileDescriptor, seen map[string]bool) error {
	if seen[fd.Path()] {
		return nil
	}
	seen[fd.Path()] = true
	if o, ok := fd.Options().(*descriptorpb.FileOptions); ok && o.GetPhpNamespace() != "" {
		for _, part := range strings.Split(o.GetPhpNamespace(), `\`) {
			if !isName(part) {
				return fmt.Errorf("%q: option php_namespace %q is not a PHP namespace: names of letters, digits and _, with one \\ between them",
					fd.Path(), o.GetPhpNamespace())
			}
		}
	}
	imports := fd.Imports()
	for i := 0; i < imports.Len(); i++ {
		if err := checkNamespaces(imports.Get(i).FileDescriptor, seen); err != nil {
			return err
		}
	}
	return nil
}

// propertyName is the PHP property of a field. json_name is a free string:
// the field's key in protojson is always it, and the property is too where
// PHP can name one so. $this is no parameter of a constructor.
func propertyName(fd protoreflect.FieldDescriptor) string {
	for _, name := range []string{fd.JSONName(), string(fd.Name())} {
		if isName(name) && name != "this" {
			return name
		}
	}
	return "PBthis"
}

// checkProperties refuses a message two of whose fields would be one PHP
// property: a field whose json_name PHP cannot name a property by has the
// property of its own name, which another field's json_name may be.
func checkProperties(ms protoreflect.MessageDescriptors) error {
	for i := 0; i < ms.Len(); i++ {
		m := ms.Get(i)
		seen := map[string]bool{}
		for _, f := range fieldsOf(m) {
			if seen[f.prop] {
				return fmt.Errorf("%s: two fields would be the PHP property $%s: give one of them another json_name", m.FullName(), f.prop)
			}
			seen[f.prop] = true
		}
		if err := checkProperties(m.Messages()); err != nil {
			return err
		}
	}
	return nil
}

// isName reports whether PHP source can have s as a name: a letter or _,
// then letters, digits and _. PHP takes the bytes above ASCII for letters
// too; no generated name needs them.
func isName(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '_', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return s != ""
}

// phpString is s as a single-quoted PHP string.
func phpString(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

// inComment is the name of a .proto file as a line comment can hold it. A
// file's name is whatever the file system allows, and a line break or ?>
// would end the comment.
func inComment(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._- ", r) {
			return r
		}
		return '_'
	}, name)
}

func studly(s string) string {
	var b strings.Builder
	up := true
	for _, r := range s {
		if r == '_' {
			up = true
			continue
		}
		if up && r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		up = false
		b.WriteRune(r)
	}
	return b.String()
}

var reserved = map[string]bool{
	"abstract": true, "and": true, "array": true, "as": true, "break": true, "callable": true, "case": true,
	"catch": true, "class": true, "clone": true, "const": true, "continue": true, "declare": true, "default": true,
	"do": true, "echo": true, "else": true, "elseif": true, "empty": true, "enddeclare": true, "endfor": true,
	"endforeach": true, "endif": true, "endswitch": true, "endwhile": true, "enum": true, "eval": true, "exit": true,
	"extends": true, "final": true, "finally": true, "fn": true, "for": true, "foreach": true, "function": true,
	"global": true, "goto": true, "if": true, "implements": true, "include": true, "instanceof": true,
	"insteadof": true, "interface": true, "isset": true, "list": true, "match": true, "namespace": true, "new": true,
	"or": true, "print": true, "private": true, "protected": true, "public": true, "readonly": true, "require": true,
	"return": true, "static": true, "switch": true, "throw": true, "trait": true, "try": true, "unset": true,
	"use": true, "var": true, "while": true, "xor": true, "yield": true, "int": true, "float": true, "bool": true,
	"string": true, "true": true, "false": true, "null": true, "void": true, "iterable": true, "object": true,
	"mixed": true, "never": true, "self": true, "parent": true,
}

// safeName prefixes PHP reserved words, as protoc's PHP generator does.
func safeName(s string) string {
	if reserved[strings.ToLower(s)] {
		return "PB" + s
	}
	return s
}

// className is the PHP class for a message or enum: nested types are joined
// with an underscore (Outer_Inner).
func className(d protoreflect.Descriptor) string {
	var parts []string
	for cur := d; cur != nil; cur = cur.Parent() {
		if _, isFile := cur.(protoreflect.FileDescriptor); isFile {
			break
		}
		parts = append([]string{string(cur.Name())}, parts...)
	}
	return safeName(strings.Join(parts, "_"))
}

func fqcn(d protoreflect.Descriptor) string {
	ns := phpNamespace(d.ParentFile())
	if ns == "" {
		return `\` + className(d)
	}
	return `\` + ns + `\` + className(d)
}

func header(b *bytes.Buffer, ns, source string) {
	fmt.Fprintf(b, "<?php\n// Generated by cairo gen from %s. Do not edit.\n\ndeclare(strict_types=1);\n\n", inComment(source))
	if ns != "" {
		fmt.Fprintf(b, "namespace %s;\n\n", ns)
	}
}

func filePath(ns, cls string) string {
	if ns == "" {
		return cls + ".php"
	}
	return strings.ReplaceAll(ns, `\`, "/") + "/" + cls + ".php"
}
