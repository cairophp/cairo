package test

import (
	"debug/elf"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// libraryThread is the extension of testdata/libthread-ext with what its
// tests ask of it: the calls of each of its groups, made on a thread that the
// extension starts and PHP knows nothing of.
type libraryThread struct {
	env   []string // loads the extension
	names []string // the functions that each group calls, by the group's number
}

func newLibraryThread(t *testing.T) libraryThread {
	t.Helper()
	l := libraryThread{env: testExtension(t, "libthread")}
	out, err := l.run(`echo json_encode(libthread_names());`, cairoBin, "php")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if err := json.Unmarshal([]byte(out), &l.names); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	return l
}

// run runs code with a PHP (a program and its first arguments) that loads the
// extension, and returns what it wrote to its output.
func (l libraryThread) run(code string, php ...string) (string, error) {
	cmd := exec.Command(php[0], append(php[1:], "-r", code)...)
	cmd.Env = append(os.Environ(), l.env...)
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		err = fmt.Errorf("%w: %s", err, exit.Stderr)
	}
	return string(out), err
}

// calls is PHP that makes the calls of the groups and writes a line for each:
// the group's functions, written before its calls so that a process which
// ends in them has said where, and what the group tells.
func (l libraryThread) calls(groups ...int) string {
	list := make([]string, len(groups))
	for i, group := range groups {
		list[i] = strconv.Itoa(group)
	}
	return `$names = libthread_names();
foreach ([` + strings.Join(list, ", ") + `] as $group) {
    echo $names[$group], " ";
    echo var_export(libthread_call($group), true), "\n";
}`
}

// own returns the groups that plain PHP has an answer for, each with its
// line: what the libraries' own functions return on this machine. A group
// that ends the process (skip) is left out, and so is one whose functions
// this machine does not have.
func (l libraryThread) own(t *testing.T, php string, skip int) (groups []int, want []string) {
	t.Helper()
	var all []int
	for group := range l.names {
		if group != skip {
			all = append(all, group)
		}
	}
	out, err := l.run(l.calls(all...), php)
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if err != nil || len(lines) != len(all) {
		t.Fatalf("plain PHP: %v\n%s", err, out)
	}
	for i, line := range lines {
		told, named := strings.CutPrefix(line, l.names[all[i]]+" ")
		if _, err := strconv.Atoi(told); !named || err != nil {
			t.Fatalf("plain PHP: %q tells of no call of %s", line, l.names[all[i]])
		}
		if told == "-1000" {
			t.Logf("not compared, this machine has no such function: %s", l.names[all[i]])
			continue
		}
		groups, want = append(groups, all[i]), append(want, line+"\n")
	}
	return groups, want
}

// A thread that a library started by itself is no PHP thread. Each library
// function that the binary defines is the library's own there: it returns
// what it returns under plain PHP, in a script and inside a request, whose
// server answers on.
func TestALibrarysOwnThreadGetsTheLibrarysCalls(t *testing.T) {
	l := newLibraryThread(t)
	php := filepath.Join(filepath.Dir(phpConfig()), "php")
	if _, err := os.Stat(php); err != nil {
		t.Skip("no php beside php-config to tell what the libraries' own functions return")
	}
	ends := slices.Index(l.names, "_exit")
	groups, want := l.own(t, php, ends)

	t.Run("script", func(t *testing.T) {
		got, err := l.run(l.calls(groups...), cairoBin, "php")
		if err != nil || got != strings.Join(want, "") {
			t.Errorf("cairo php: %v\n%s\nand plain PHP:\n%s", err, got, strings.Join(want, ""))
		}
	})
	t.Run("request", func(t *testing.T) {
		s := serveOnOneThread(t, "testdata/libthread-ext/server.php", l.env...)
		for i, group := range groups {
			got, err := s.fetch("/call?n=" + strconv.Itoa(group))
			if err != nil {
				t.Fatalf("%s: %v\n%s", l.names[group], err, s.logs.String())
			}
			if got != want[i] {
				t.Errorf("in a request: %q, and under plain PHP: %q", got, want[i])
			}
		}
		if pong, err := s.fetch("/ping"); err != nil || pong != "pong" {
			t.Errorf("the server after the calls: %q, %v", pong, err)
		}
	})
	t.Run("_exit", func(t *testing.T) {
		for _, program := range [][]string{{php}, {cairoBin, "php"}} {
			out, err := l.run(l.calls(ends), program...)
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Errorf("%s: a library's thread ended the process with 42, and it ended with %v (%s)", filepath.Base(program[0]), err, out)
			}
		}
	})
}

// ownExport tells the dynamic symbols of the binary that are no library's
// function: cgo's own, and the functions that Go exports to C, which this
// repository names go and a capital.
var ownExport = regexp.MustCompile(`^(_cgo_|crosscall2$|go[A-Z])`)

// definedFunctions returns the functions among the binary's dynamic symbols
// that it defines over a library's, and skips the test where those symbols
// are not such functions alone.
func definedFunctions(t *testing.T) []string {
	t.Helper()
	bin, err := elf.Open(cairoBin)
	if err != nil {
		t.Fatal(err)
	}
	defer bin.Close()
	libraries, err := bin.ImportedLibraries()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(libraries, func(name string) bool { return strings.HasPrefix(name, "libphp") }) {
		t.Skip("PHP is in the binary, which exports all of PHP's functions to the extensions it loads: its dynamic symbols are not the libraries' functions alone")
	}
	symbols, err := bin.DynamicSymbols()
	if err != nil {
		t.Fatal(err)
	}
	var defined []string
	for _, symbol := range symbols {
		kind := elf.ST_TYPE(symbol.Info)
		if symbol.Section != elf.SHN_UNDEF && (kind == elf.STT_FUNC || kind == elf.STT_GNU_IFUNC) && !ownExport.MatchString(symbol.Name) {
			defined = append(defined, symbol.Name)
		}
	}
	return defined
}

// What PHP itself calls and no library does: the thread it runs on is PHP's.
var calledByPHPAlone = map[string]bool{"zend_handle_delayed_oom": true, "zend_fcall_interrupt": true, "zend_get_executed_lineno": true}

// Every library function that the binary defines is one that libthread.c
// calls on a thread of its own: a function that joins them without a group
// there fails here.
func TestEveryFunctionTheBinaryDefinesIsCalledOnALibrarysThread(t *testing.T) {
	l := newLibraryThread(t)
	called := map[string]bool{}
	for _, names := range l.names {
		for _, name := range strings.Split(names, ", ") {
			called[name] = true
		}
	}
	defined := definedFunctions(t)
	if len(defined) == 0 {
		t.Fatal("the binary defines no library function among its dynamic symbols: the test reads the wrong ones")
	}
	for _, name := range defined {
		if !called[name] && !calledByPHPAlone[name] {
			t.Errorf("the binary defines %s(), which no group of testdata/libthread-ext/libthread.c calls", name)
		}
	}
}
