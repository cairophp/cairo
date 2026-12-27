package test

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Cairo's C reads the thread's PHP globals through a thread-local pointer
// only when its build says so (internal/core/tsrm_cache.c). A build script
// that lost the flag would still build and pass every test, a fifth slower
// at a fiber switch: this is what notices.
func TestBuildsReadPHPGlobalsThroughAPointer(t *testing.T) {
	const cache, own = "-DZEND_ENABLE_STATIC_TSRMLS_CACHE=1", "-DZEND_COMPILE_DL_EXT=1"
	flags := regexp.MustCompile(`(?m)^export CGO_CFLAGS\s*=.*$`)
	for _, c := range []struct {
		file      string
		ownsCache bool // PHP is a library of its own: the binary has its own pointer
	}{
		{"../Makefile", true},
		{"../scripts/build-static.sh", false},
	} {
		source, err := os.ReadFile(c.file)
		if err != nil {
			t.Fatal(err)
		}
		line := flags.FindString(string(source))
		if !strings.Contains(line, cache) {
			t.Errorf("%s: CGO_CFLAGS lacks %s", c.file, cache)
		}
		if strings.Contains(line, own) != c.ownsCache {
			t.Errorf("%s: %s is for the build whose PHP is a library of its own, and for no other", c.file, own)
		}
	}
}

// Every place that gives a thread its PHP globals, or takes them back, tells
// the pointer: a thread that kept a stale one would read freed memory.
func TestEveryThreadSetsAndForgetsItsPointer(t *testing.T) {
	follows := map[string]string{
		"php_tsrm_startup();": "cairo_tsrm_cache_set();",
		"ts_resource(0);":     "cairo_tsrm_cache_set();",
		"ts_free_thread();":   "cairo_tsrm_cache_forget();",
		"tsrm_shutdown();":    "cairo_tsrm_cache_forget();",
	}
	for _, dir := range []string{"../internal/core", "../internal/sapi"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), ".c") {
				continue
			}
			source, err := os.ReadFile(dir + "/" + e.Name())
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(string(source), "\n")
			for i, line := range lines {
				code := strings.TrimSpace(line)
				if strings.HasPrefix(code, "//") {
					continue
				}
				for call, next := range follows {
					if strings.HasSuffix(code, call) && (i+1 >= len(lines) || strings.TrimSpace(lines[i+1]) != next) {
						t.Errorf("%s/%s:%d: %s is not followed by %s", dir, e.Name(), i+1, call, next)
					}
				}
			}
		}
	}
}
