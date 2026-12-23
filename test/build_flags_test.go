package test

import (
	"os"
	"regexp"
	"testing"
)

// The cgo flags of each build name the PHP version they compile against: its
// headers are at the same path for every version, and Go's build cache keys
// cgo code by the flags, not by the headers.
func TestBuildsNameThePHPOfTheirCgoCode(t *testing.T) {
	for file, flags := range map[string]*regexp.Regexp{
		"../scripts/build-static.sh": regexp.MustCompile(`(?m)^export CGO_CFLAGS=".*-DCAIRO_PHP_VERNUM=\$\(\$PHP_CONFIG --vernum\)`),
		"../Makefile":                regexp.MustCompile(`(?m)^export CGO_CFLAGS\s*=.*-DCAIRO_PHP_VERNUM=\$\(shell \$\(PHP_CONFIG\) --vernum\)`),
	} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !flags.Match(b) {
			t.Errorf("%s: the cgo flags do not name the PHP version", file)
		}
	}
}
