package config

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Aliases that repeat aliases are refused once they make more values than
// a file of settings has, quickly and without the memory they would take.
func TestAliasesAreBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString("cairo: \"0.18\"\nhttp:\n  - &a\n    listen: \":8080\"\n    static:\n")
	for i := range 2000 {
		fmt.Fprintf(&b, "      /s%d: s%d\n", i, i)
	}
	for range 2000 {
		b.WriteString("  - *a\n")
	}
	start := time.Now()
	_, err := Parse("cairo.yml", []byte(b.String()), env(nil))
	if err == nil || !strings.Contains(err.Error(), "aliases") {
		t.Errorf("got %v, want the file refused for its aliases", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("refused after %s", took.Round(time.Millisecond))
	}
}

// An ini value from the environment is a quoted string on its php.ini line,
// whatever its characters; one written in the file is php.ini's own.
func TestINIValueFromTheEnvironmentIsAString(t *testing.T) {
	data := "cairo: \"0.18\"\nini:\n  redis.session.password: ${PASS}\n  error_reporting: E_ALL & ~E_DEPRECATED\n"
	f, err := Parse("cairo.yml", []byte(data), env(map[string]string{"PASS": `p;a"s\s${X}&{|}`}))
	if err != nil {
		t.Fatal(err)
	}
	want := "error_reporting=E_ALL & ~E_DEPRECATED\n" + `redis.session.password="p;a\"s\\s\${X}&{|}"` + "\n"
	if got := f.INILines(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// A value from the environment that is wrong for its setting is named by
// its text in the file, never shown: it may be a secret in the wrong place.
func TestMistakeNamesTheVariableNotItsValue(t *testing.T) {
	for _, data := range []string{
		"cairo: \"0.18\"\nthreads: ${SECRET}\n",
		"cairo: \"0.18\"\nlimits:\n  max_memory: ${SECRET}\n",
		"cairo: \"0.18\"\nlimits:\n  max_requests: ${SECRET}\n",
	} {
		_, err := Parse("cairo.yml", []byte(data), env(map[string]string{"SECRET": "hunter2-value"}))
		if err == nil || strings.Contains(err.Error(), "hunter2") || !strings.Contains(err.Error(), "${SECRET}") {
			t.Errorf("%q: got %v, want an error that names ${SECRET} and not its value", data, err)
		}
	}
}

// Every ini value is one setting: quoted, unless php.ini must read it bare
// (a number or a size, a boolean word, an expression of E_ constants).
func TestINIValueIsOneSetting(t *testing.T) {
	data := "cairo: \"0.18\"\nini:\n" +
		"  error_prepend_string: 'x\" ; memory_limit=-1 ; \"y'\n" +
		"  session.name: 'a;b&c'\n" +
		"  memory_limit: 256M\n" +
		"  display_errors: On\n" +
		"  error_reporting: E_ALL & ~E_DEPRECATED\n" +
		"  arg_separator.output: 'PHP_EOL'\n"
	f, err := Parse("cairo.yml", []byte(data), env(nil))
	if err != nil {
		t.Fatal(err)
	}
	want := "arg_separator.output=\"PHP_EOL\"\n" +
		"display_errors=On\n" +
		"error_prepend_string=\"x\\\" ; memory_limit=-1 ; \\\"y\"\n" +
		"error_reporting=E_ALL & ~E_DEPRECATED\n" +
		"memory_limit=256M\n" +
		"session.name=\"a;b&c\"\n"
	if got := f.INILines(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if _, err := Parse("cairo.yml", []byte("cairo: \"0.18\"\nini:\n  session.name: \"a\\nmemory_limit=-1\"\n"), env(nil)); err == nil {
		t.Error("a value with a line break was taken")
	}
}
