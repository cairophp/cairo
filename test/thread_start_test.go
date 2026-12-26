package test

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// How a PHP thread serves its requests is settled as it starts, by Cairo's
// own PHP code: a request that calls what settles it changes nothing for the
// requests that come to its thread after it.
func TestARequestSettlesNothingForTheNextOnes(t *testing.T) {
	app, err := filepath.Abs("testdata/thread-start")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, mode, routes string
		finds, settle      string
	}{
		{"fibers", "fibers", "1", "/finds", "/settle"},
		{"isolated", "isolated", "1", "/finds", "/settle"},
		{"classic with routes", "classic", "1", "/finds", "/settle"},
		{"a script beside routes", "classic", "1", "/finds.php", "/settle.php"},
		{"scripts alone", "classic", "", "/finds.php", "/settle.php"},
		{"a folder", "", "", "/finds.php", "/settle.php"},
	} {
		t.Run(c.name, func(t *testing.T) {
			addr := freeAddr()
			args := []string{filepath.Join(app, "server.php")}
			if c.mode == "" {
				args = []string{filepath.Join(app, "site"), "--listen", addr, "--threads", "1"}
			}
			env := []string{"CAIRO_HTTP=" + addr, "CAIRO_CONCURRENCY=" + c.mode, "CAIRO_TEST_GREETING=hello"}
			if c.routes != "" {
				env = append(env, "CAIRO_TEST_ROUTES="+c.routes)
			}
			base := startScripts(t, addr, args, env)
			get := func(path string) string {
				t.Helper()
				res, body := classicGet(t, http.DefaultClient, base+path)
				if res.StatusCode != 200 {
					t.Fatalf("%s: %d %q", path, res.StatusCode, body)
				}
				return body
			}
			first := get(c.finds)
			for _, want := range []string{`"greeting":"hello"`, `"left":false`, `"suspends":true`, `"listed":0`} {
				if !strings.Contains(first, want) {
					t.Errorf("the first request finds %s, want %s", first, want)
				}
			}
			for round := 1; round <= 2; round++ {
				if called := get(c.settle); called != "called" {
					t.Fatalf("%s: %q", c.settle, called)
				}
				if again := get(c.finds); again != first {
					t.Errorf("round %d: a later request finds\n%s, want what the first one found\n%s", round, again, first)
				}
			}
		})
	}
}
