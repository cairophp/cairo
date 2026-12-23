package test

import (
	"os"
	"path/filepath"
	"testing"
)

// A catch reads what the locals of its function held when a function of
// PHP's own threw, also in code that the JIT compiled. A trace that kept
// such a local in a register did not store it before the catch ran
// (php/php-src#24445), so the catch read what the local held when the trace
// began, or found it unset: the server's JIT keeps no local in a register.
func TestACatchReadsItsLocalsInCompiledCode(t *testing.T) {
	// opcache keeps no file that changed in the last two seconds, and the JIT
	// compiles only what opcache keeps: a file just written would pass here.
	ini := filepath.Join(t.TempDir(), "php.ini")
	if err := os.WriteFile(ini, []byte("opcache.file_update_protection=0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := serveOnOneThread(t, "testdata/jit-catch/server.php", "CAIRO_PHP_INI="+ini)
	for i := range 20 {
		body, err := s.fetch("/caught")
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Counted   int  `json:"counted"`
			Size      *int `json:"size"`
			JIT, Kept bool
		}
		decode(t, body, &got)
		if !got.JIT {
			t.Skip("the PHP of this binary has no JIT")
		}
		if !got.Kept {
			t.Fatalf("opcache does not keep the test's code, so nothing compiled it: %s", body)
		}
		if got.Counted != 1000 || got.Size == nil || *got.Size != 1 {
			t.Fatalf("request %d: the catches read %s, want counted 1000 and size 1", i+1, body)
		}
	}
}
