package config

import (
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// expand replaces ${NAME} and ${NAME:-default} in the values of the tree
// (never in keys) with the environment's: a file says where a secret or an
// address comes from, and the environment of each machine has it. $$ writes
// a $. A name that is not set and has no default is an error: a server that
// started with an empty password or address would fail later and further
// from the cause. from gets the text in the file of each value it changed.
func expand(n *yaml.Node, lookup func(string) (string, bool), from map[*yaml.Node]string) error {
	switch n.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, c := range n.Content {
			if err := expand(c, lookup, from); err != nil {
				return err
			}
		}
	case yaml.MappingNode:
		for i := 1; i < len(n.Content); i += 2 {
			if err := expand(n.Content[i], lookup, from); err != nil {
				return err
			}
		}
	case yaml.ScalarNode:
		if !strings.Contains(n.Value, "$") {
			return nil
		}
		v, err := expandString(n.Value, lookup)
		if err != nil {
			return fmt.Errorf("%d: %w", n.Line, err)
		}
		if strings.ContainsAny(v, "\n\r\x00") {
			return fmt.Errorf("%d: the environment gives this value a line break or a NUL byte", n.Line)
		}
		from[n] = n.Value
		n.Value, n.Tag = v, "!!str"
	}
	return nil
}

func expandString(s string, lookup func(string) (string, bool)) (string, error) {
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '$')
		if i < 0 || i == len(s)-1 {
			b.WriteString(s)
			return b.String(), nil
		}
		b.WriteString(s[:i])
		switch s[i+1] {
		case '$':
			b.WriteByte('$')
			s = s[i+2:]
			continue
		case '{':
		default:
			b.WriteByte('$')
			s = s[i+1:]
			continue
		}
		end := strings.IndexByte(s[i:], '}')
		if end < 0 {
			return "", errors.New("${ without its }")
		}
		v, err := variable(s[i+2:i+end], lookup)
		if err != nil {
			return "", err
		}
		b.WriteString(v)
		s = s[i+end+1:]
	}
}

// variable is the value of NAME or NAME:-default. The default is taken when
// the variable is not set or empty, as a shell and Docker Compose take it.
func variable(expr string, lookup func(string) (string, bool)) (string, error) {
	name, def, hasDef := strings.Cut(expr, ":-")
	if !validName(name) {
		return "", fmt.Errorf("${%s}: not a variable's name", expr)
	}
	if v, ok := lookup(name); ok && v != "" {
		return v, nil
	}
	if hasDef {
		return def, nil
	}
	if _, ok := lookup(name); ok {
		return "", nil
	}
	return "", fmt.Errorf("the environment has no %s (write ${%s:-value} for a default)", name, name)
}

func validName(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	for i, c := range name {
		switch {
		case c == '_', c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}
