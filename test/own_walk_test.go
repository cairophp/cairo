package test

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// A walk of own_walk.h gives what PHP's own loop gives, and what its body
// runs can write to the array meanwhile: the walk holds the array it began
// with. With opcache a literal array of the script is one that nobody
// counts, which a walk must read without a count of its own. Before PHP 8.5
// opcache can be an extension of its own, which a server loads by itself
// and the command line does not.
func TestAWalkHoldsWhatItWalks(t *testing.T) {
	env := testExtension(t, "walk")
	cached := []string{"-d", "opcache.enable_cli=1", "-d", "opcache.file_update_protection=0"}
	has, err := exec.Command(cairoBin, "php", "-r", `echo (int) extension_loaded("Zend OPcache");`).Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(has) == "0" {
		cached = append([]string{"-d", "zend_extension=opcache"}, cached...)
	}
	for name, flags := range map[string][]string{"as a script runs": nil, "with opcache": cached} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command(cairoBin, append(append([]string{"php"}, flags...), "testdata/walk-ext/check.php")...)
			cmd.Env = append(os.Environ(), env...)
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.HasPrefix(string(out), "ok ") {
				t.Fatalf("%v\n%s", err, out)
			}
			shared := strings.Contains(string(out), "a literal is everyone's")
			if flags != nil && !shared && os.Getenv("CAIRO_TEST_NO_OPCACHE") == "" {
				t.Fatalf("opcache did not hold the script's literal: %s", out)
			}
		})
	}
}
