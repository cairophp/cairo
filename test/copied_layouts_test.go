package test

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Every field that Cairo copied of a struct of PHP's extensions is compared
// with PHP's own header when PHP is built (scripts/check-layouts.sh): a
// field added to the copies without its line in the check would be read on
// trust.
func TestEveryCopiedFieldIsChecked(t *testing.T) {
	copies, err := os.ReadFile("../internal/sapi/copied_layouts.h")
	if err != nil {
		t.Fatal(err)
	}
	check, err := os.ReadFile("../scripts/php-layouts/check.c")
	if err != nil {
		t.Fatal(err)
	}
	structs := regexp.MustCompile(`(?s)typedef struct \{\n(.*?)\} (\w+);`).FindAllStringSubmatch(string(copies), -1)
	if len(structs) == 0 {
		t.Fatal("no struct found in copied_layouts.h")
	}
	field := regexp.MustCompile(`(\w+);`)
	for _, s := range structs {
		for _, line := range strings.Split(strings.TrimSpace(s[1]), "\n") {
			name := field.FindStringSubmatch(line)
			if name == nil {
				t.Fatalf("%s: no field in %q", s[2], line)
			}
			if !regexp.MustCompile(`SAME\(` + s[2] + `, \w+, ` + name[1] + `\);`).Match(check) {
				t.Errorf("%s.%s has no line in scripts/php-layouts/check.c", s[2], name[1])
			}
		}
	}
}
