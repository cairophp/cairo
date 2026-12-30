package test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Handlers made in the files that Composer's autoload runs, in functions,
// methods and conditions, some on a line with another that looks the same:
// each thread has each one from where it is written.
func TestRunFindsHandlersOfComposerFiles(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		for _, opcache := range []string{"1", "0"} {
			t.Run(mode+", opcache "+opcache, func(t *testing.T) {
				t.Parallel()
				file := filepath.Join(t.TempDir(), "cairo.yml")
				yml := fmt.Sprintf("app:\n  mode: %s\nthreads: 2\nini:\n  opcache.enable: %s\n  opcache.enable_cli: %[2]s\n", mode, opcache)
				if err := os.WriteFile(file, []byte(yml), 0o644); err != nil {
					t.Fatal(err)
				}
				p := serveProgram(t, "", []string{"--config", file, "testdata/run/composer/server.php"})
				for range 4 {
					for _, name := range []string{"top", "function", "condition", "inner", "method", "trait", "here"} {
						if got := p.get("/" + name); got != name {
							t.Errorf("/%s: %q", name, got)
						}
					}
					if got := p.get("/used"); !regexp.MustCompile(`^used[1-4]$`).MatchString(got) {
						t.Errorf("/used: %q", got)
					}
				}
				p.ended(p.stop(), 0, "")
				// Config::mode(), which that autoload asks: on the program's
				// thread and on the two that answer.
				if all, right := strings.Count(p.logs.String(), "mode: "), strings.Count(p.logs.String(), "mode: "+mode); all < 3 || right != all {
					t.Errorf("%d of %d threads say the mode is %s, want all of 3 or more\n%s", right, all, mode, p.logs.String())
				}
			})
		}
	}
}

// Closures of one line look the same but for where they stand on it: nested,
// side by side, in a function, in a method and in a file that the program
// includes. Each thread has for each route the one that the program gave it.
func TestRunTellsClosuresOfOneLineApart(t *testing.T) {
	for _, opcache := range []string{"1", "0"} {
		t.Run("opcache="+opcache, func(t *testing.T) {
			t.Parallel()
			p := serveProgram(t, "", []string{"--threads", "3", "-d", "opcache.enable=" + opcache, "-d", "opcache.enable_cli=" + opcache, "testdata/run/oneline/server.php"})
			for range 6 { // more than there are threads
				for path, want := range map[string]string{
					"/nested": "nested", "/inner": "innermost", "/a": "a", "/b": "b", "/c": "c",
					"/pair/0": "function 1", "/pair/1": "function 2", "/pair/2": "method 1", "/pair/3": "method 2",
					"/file/1": "file 1", "/file/2": "file 2",
					"/assigns": "assigned and assigned", "/typo": "[]",
				} {
					if got := p.get(path); got != want {
						t.Errorf("%s: %q, want %q", path, got, want)
					}
				}
			}
			if status := p.stop(); status != 0 {
				t.Errorf("exit status %d\n%s", status, p.logs.String())
			}
			// A variable that the program had not is none on the threads, not a null.
			if n := strings.Count(p.logs.String(), "Undefined variable $typo"); n != 6 {
				t.Errorf("%d warnings of 6 requests that read a variable nobody set\n%s", n, p.logs.String())
			}
		})
	}
}

// A script has no offload thread and a program has none until its servers
// start: a job runs in place there, and its result and its failure are those
// of a job on an offload thread.
func TestRunOffload(t *testing.T) {
	const bad = "DomainException: not this word"
	p := runProgram(t, "", []string{"testdata/run/offload.php"})
	p.ended(p.end(), 0, "BEFORE, "+bad+"\nAFTER, "+bad+"\n")
	for _, threads := range []string{"1", "2"} {
		t.Run(threads+" threads", func(t *testing.T) {
			p := runProgram(t, "", []string{"--threads", threads, "--offload-threads", "2", "testdata/run/offload.php"}, "CAIRO_SERVES="+freeAddr())
			p.ended(p.end(), 0, "BEFORE, "+bad+"\nBESIDE, "+bad+"\nAFTER, "+bad+"\n")
		})
	}
}

// The threads that answer a program's requests have what it set with the
// functions of PHP's extensions, the loader of XML's external entities among
// it, the classes that its functions declared, and objects of PHP's own that
// are made of others.
func TestRunCopiesSettingsAndLateClasses(t *testing.T) {
	const want = `{"inside":"inside made","days":"4 from 2026-01-01","wrapper":"a note","filter":"abc","default":{"http":{"timeout":3.5}},` +
		`"xml errors":true,"entities":true,"mbstring":"ISO-8859-1 12307","mysqli":0}`
	for _, mode := range []string{"fiber", "isolated", "classic"} {
		for _, opcache := range []string{"1", "0"} {
			t.Run(mode+", opcache "+opcache, func(t *testing.T) {
				t.Parallel()
				p := serveProgram(t, "", []string{"--threads", "2", "--mode", mode, "-d", "opcache.enable=" + opcache, "-d", "opcache.enable_cli=" + opcache, "testdata/run/copied.php"})
				for range 4 {
					if got := p.get("/"); got != want {
						t.Errorf("got  %s\nwant %s", got, want)
					}
				}
			})
		}
	}
}
