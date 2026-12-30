package test

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// TestPHPBuildHasOpcacheAndExtensions checks the default build (scripts/build-php.sh):
// opcache runs under the cairo SAPI and the wider extension set is loaded.
func TestPHPBuildHasOpcacheAndExtensions(t *testing.T) {
	raw := get(t, "/php/extensions")
	var out struct {
		SAPI       string          `json:"sapi"`
		Pcntl      []string        `json:"pcntl"`
		Extensions map[string]bool `json:"extensions"`
		Opcache    struct {
			Loaded, Enabled, Cached bool
			JIT                     *bool
			Runtime                 map[string]bool
		} `json:"opcache"`
		Checks map[string]any `json:"checks"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	if !out.Extensions["mbstring"] {
		t.Skip("PHP was built before the wider extension set; run make php again")
	}
	// A handler of a program: the program's own code has cli (run_mode_test.go).
	if out.SAPI != "cairo" {
		t.Fatalf("PHP_SAPI in a handler = %q, want cairo", out.SAPI)
	}
	if !slices.Contains(out.Pcntl, "pcntl_signal") || slices.Contains(out.Pcntl, "pcntl_fork") {
		t.Errorf("pcntl functions of a program: %v", out.Pcntl)
	}
	for name, ok := range out.Extensions {
		if !ok {
			t.Errorf("extension %s is not loaded", name)
		}
	}
	// The static binary has no opcache before PHP 8.5 (scripts/build-static.sh).
	if os.Getenv("CAIRO_TEST_NO_OPCACHE") == "" && (!out.Opcache.Loaded || !out.Opcache.Enabled || !out.Opcache.Cached) {
		t.Errorf("opcache = %+v, want loaded, enabled and caching the route file", out.Opcache)
	}
	// Cairo turns the JIT on where PHP has it (none in the static binary
	// before PHP 8.5): PHP 8.4 and later leave it off by default.
	if out.Opcache.JIT != nil && !*out.Opcache.JIT {
		t.Error("opcache's JIT is built in but off")
	}
	// Cairo writes its own PHP files when it starts. Opcache has to hold
	// them all the same, or every PHP thread compiles them for itself.
	for _, part := range []string{"core", "extension", "onUse"} {
		if os.Getenv("CAIRO_TEST_NO_OPCACHE") == "" && !out.Opcache.Runtime[part] {
			t.Errorf("opcache does not hold Cairo's own PHP file (%s): %+v", part, out.Opcache.Runtime)
		}
	}
	want := map[string]any{
		"mb_strtoupper": "ÜMLAUT", "bcadd": "0.3", "sodium": float64(32), "intl": "1,234,567.5", "sqlite": float64(42),
	}
	for k, v := range want {
		if out.Checks[k] != v {
			t.Errorf("%s = %#v, want %#v", k, out.Checks[k], v)
		}
	}
}
