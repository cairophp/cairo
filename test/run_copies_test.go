package test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
			})
		}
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
