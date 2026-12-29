package config

import (
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// scalarDecoder is a type read from one scalar: a duration, a size, a switch.
type scalarDecoder interface {
	decodeScalar(n *yaml.Node) error
}

// shortDecoder is a section that has a short form, one value: an entry's name
// alone, false for all of it.
type shortDecoder interface {
	decodeShort(n *yaml.Node) error
}

// decoder reads a node tree into a struct by the fields' yaml tags. It is
// strict where yaml's own decoder is not, so that a typo is an error that
// names its line and key rather than a setting that silently does nothing:
// an unknown key, a key twice, a value of the wrong type.
type decoder struct {
	lines   map[string]int        // a key's path => its line
	from    map[*yaml.Node]string // a value from the environment => its text in the file
	fromEnv map[string]bool       // the paths of such values
	budget  int                   // the values left to read
}

// maxValues bounds the values a file is read into. An alias (*name) reads
// its anchor's values again, so a small file of aliases to aliases could
// make billions; no file of settings has near this many.
const maxValues = 100_000

// got is the value of n for a message: the value, or for one from the
// environment its text in the file, ${NAME}, which may name a secret.
func (d *decoder) got(n *yaml.Node) string {
	if text, ok := d.from[n]; ok {
		return "got the value of " + text
	}
	return fmt.Sprintf("got %q", n.Value)
}

// settingError is a mistake in the file, at a line and a key.
type settingError struct {
	line int
	path string
	msg  string
}

func (e *settingError) Error() string {
	return fmt.Sprintf("%d: %s: %s", e.line, e.path, e.msg)
}

func (d *decoder) fail(n *yaml.Node, path, format string, args ...any) error {
	return &settingError{line: n.Line, path: path, msg: fmt.Sprintf(format, args...)}
}

func (d *decoder) decode(n *yaml.Node, v reflect.Value, path string) error {
	if n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	if d.budget--; d.budget < 0 {
		return d.fail(n, path, "more than %d values: aliases that repeat aliases?", maxValues)
	}
	if _, ok := d.from[n]; ok {
		d.fromEnv[path] = true
	}
	if s, ok := v.Addr().Interface().(scalarDecoder); ok {
		if n.Kind != yaml.ScalarNode || isNull(n) {
			return d.fail(n, path, "want a single value")
		}
		if err := s.decodeScalar(n); err != nil {
			return d.fail(n, path, "%s, %s", err.Error(), d.got(n))
		}
		return nil
	}
	if s, ok := v.Addr().Interface().(shortDecoder); ok && n.Kind == yaml.ScalarNode && !isNull(n) {
		if err := s.decodeShort(n); err != nil {
			return d.fail(n, path, "%s, %s", err.Error(), d.got(n))
		}
		return nil
	}
	switch v.Kind() {
	case reflect.Pointer:
		return d.pointer(n, v, path)
	case reflect.Struct:
		return d.mapping(n, v, path)
	case reflect.Slice:
		return d.sequence(n, v, path)
	case reflect.Map:
		return d.dict(n, v, path)
	}
	if n.Kind != yaml.ScalarNode || isNull(n) {
		return d.fail(n, path, "want a single value")
	}
	return d.scalar(n, v, path)
}

// pointer is an optional setting. A section (a struct) may also be true, for
// Cairo's defaults, false or nothing at all: `compress: true`, `health:`.
func (d *decoder) pointer(n *yaml.Node, v reflect.Value, path string) error {
	elem := v.Type().Elem()
	if elem.Kind() == reflect.Struct && n.Kind == yaml.ScalarNode {
		if !readsValue(reflect.New(elem).Interface()) {
			switch {
			case n.Value == "false":
				return nil
			case n.Value == "true" || isNull(n):
				v.Set(reflect.New(elem))
				return nil
			}
			return d.fail(n, path, "want true, false or the section's settings")
		}
	}
	p := reflect.New(elem)
	if err := d.decode(n, p.Elem(), path); err != nil {
		return err
	}
	v.Set(p)
	return nil
}

// readsValue says whether the section reads a single value by itself.
func readsValue(section any) bool {
	_, scalar := section.(scalarDecoder)
	_, short := section.(shortDecoder)
	return scalar || short
}

func (d *decoder) mapping(n *yaml.Node, v reflect.Value, path string) error {
	if isNull(n) {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return d.fail(n, pathOr(path), "want the section's settings, one per line as key: value")
	}
	fields := fieldsOf(v.Type())
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]
		at := join(path, key.Value)
		idx, ok := fields[key.Value]
		switch {
		case !ok:
			return d.fail(key, at, "no such setting (%s has %s)", pathOr(path), strings.Join(sortedKeys(fields), ", "))
		case seen[key.Value]:
			return d.fail(key, at, "set twice")
		}
		seen[key.Value] = true
		d.lines[at] = key.Line
		if err := d.decode(value, v.Field(idx), at); err != nil {
			return err
		}
	}
	return nil
}

func (d *decoder) sequence(n *yaml.Node, v reflect.Value, path string) error {
	if isNull(n) {
		return nil
	}
	if n.Kind != yaml.SequenceNode {
		return d.fail(n, path, "want a list, one item per line after a -")
	}
	s := reflect.MakeSlice(v.Type(), len(n.Content), len(n.Content))
	for i, item := range n.Content {
		at := path + "[" + strconv.Itoa(i) + "]"
		d.lines[at] = item.Line
		if err := d.decode(item, s.Index(i), at); err != nil {
			return err
		}
	}
	v.Set(s)
	return nil
}

// dict is a mapping whose keys are the file's own (ini settings, static
// prefixes), not settings of Cairo's.
func (d *decoder) dict(n *yaml.Node, v reflect.Value, path string) error {
	if isNull(n) {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return d.fail(n, path, "want key: value lines")
	}
	m := reflect.MakeMapWithSize(v.Type(), len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]
		at := join(path, key.Value)
		if m.MapIndex(reflect.ValueOf(key.Value)).IsValid() {
			return d.fail(key, at, "set twice")
		}
		d.lines[at] = key.Line
		elem := reflect.New(v.Type().Elem()).Elem()
		if err := d.decode(value, elem, at); err != nil {
			return err
		}
		m.SetMapIndex(reflect.ValueOf(key.Value), elem)
	}
	v.Set(m)
	return nil
}

// scalar reads a value by its text, not by the type YAML gave it, so that
// `php: 8.10` is the string "8.10" and a value from the environment reads as
// it would have written in the file.
func (d *decoder) scalar(n *yaml.Node, v reflect.Value, path string) error {
	switch v.Kind() {
	case reflect.String:
		v.SetString(n.Value)
	case reflect.Bool:
		switch n.Value {
		case "true":
			v.SetBool(true)
		case "false":
			v.SetBool(false)
		default:
			return d.fail(n, path, "want true or false, %s", d.got(n))
		}
	case reflect.Int:
		i, err := strconv.Atoi(n.Value)
		if err != nil {
			return d.fail(n, path, "want a whole number, %s", d.got(n))
		}
		v.SetInt(int64(i))
	case reflect.Float64:
		f, err := strconv.ParseFloat(n.Value, 64)
		if err != nil {
			return d.fail(n, path, "want a number, %s", d.got(n))
		}
		v.SetFloat(f)
	default:
		panic("config: no decoder for " + v.Type().String())
	}
	return nil
}

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}

// fieldsOf maps a struct's yaml keys to its fields.
func fieldsOf(t reflect.Type) map[string]int {
	fields := make(map[string]int, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		if name, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ","); name != "" && name != "-" {
			fields[name] = i
		}
	}
	return fields
}

func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func pathOr(path string) string {
	if path == "" {
		return "the file"
	}
	return path
}
