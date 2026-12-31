package test

import (
	"os"
	"path/filepath"
	"testing"
)

// A static method called on an object ($this->method()), in code that the
// JIT compiled. PHP's VM stack is made of pages, and a frame that begins a
// new one gives it back when it ends. The JIT took the frame of such a call
// for one that never begins a page, so the page stayed and everything after
// it wrote past the end of the page before: memory of whatever lay there. A
// fiber's page is 16 KiB, so a request comes to the end of one often. PHP is
// built with scripts/php-patches/jit-static-call-*.patch.
func TestAStaticMethodCalledOnAnObjectInCompiledCode(t *testing.T) {
	// opcache keeps no file that changed in the last two seconds, and the JIT
	// compiles only what opcache keeps.
	ini := filepath.Join(t.TempDir(), "php.ini")
	if err := os.WriteFile(ini, []byte("opcache.file_update_protection=0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := serveOnOneThread(t, "testdata/jit-static-call/server.php", "CAIRO_PHP_INI="+ini)
	for i := range 5 {
		body, err := s.fetch("/sums")
		if err != nil {
			t.Fatalf("request %d: %v", i+1, err)
		}
		var got struct {
			Sum, Changed int
			JIT, Kept    bool
		}
		decode(t, body, &got)
		if !got.JIT {
			t.Skip("the PHP of this binary has no JIT")
		}
		if !got.Kept {
			t.Fatalf("opcache does not keep the test's code, so nothing compiled it: %s", body)
		}
		if got.Sum != 9000 || got.Changed != 0 {
			t.Fatalf("request %d: %s, want a sum of 9000 and no text changed", i+1, body)
		}
	}
}
