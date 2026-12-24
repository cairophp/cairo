package test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// opcache's optimizer makes one comparison of a negated one: !($a < $b)
// becomes $b <= $a, and before PHP 8.5 `== false` and `!= true` become that
// negation first. For NAN, which is neither more nor less than anything, the
// two differ, and opcache is on in a server and off for a script of
// `cairo php`: a line of Cairo's PHP that negates a comparison so would give
// one answer here and another there (with !($timeout > 0), a time that is NAN
// is none in a script and no limit in a request).
// scripts/negated-comparisons.php lists such lines, and the runtime's PHP has
// none. Which expressions opcache turns round was run on PHP 8.3 to 8.6: the
// first cases are those, the others the ways to say the same that it leaves
// alone.
func TestCairosPHPNegatesNoComparison(t *testing.T) {
	script, err := filepath.Abs("../scripts/negated-comparisons.php")
	if err != nil {
		t.Fatal(err)
	}
	list := func(t *testing.T, files ...string) string {
		t.Helper()
		got := runCLI(t, cliRun{args: append([]string{"php", script}, files...)})
		if got.status != 0 || got.stderr != "" {
			t.Fatalf("status %d, stderr %q, stdout %q", got.status, got.stderr, got.stdout)
		}
		return got.stdout
	}

	t.Run("the script lists what opcache turns round", func(t *testing.T) {
		cases := []struct{ php, listed string }{
			{`!($a > 0)`, `!($a > 0)`},
			{`!($a >= $b)`, `!($a >= $b)`},
			{`!($a < 1.5)`, `!($a < 1.5)`},
			{`!($a <= f($b, [1]))`, `!($a <= f($b, [1]))`},
			{`! ( ($a > 0) )`, `! ( ($a > 0) )`},
			{`!(bool) ($a > 0)`, `!(bool) ($a > 0)`},
			{`empty($a > 0)`, `empty($a > 0)`},
			{`$b && !($a > 0)`, `!($a > 0)`},
			{`$a > 0 == false`, `== false`},
			{`false == ($a > 0)`, `false ==`},
			{`($a > 0) != true`, `!= true`},
			{`$a > 0 <> \TRUE`, `<> \TRUE`},

			{`$a <= 0`, ``},
			{`$a > 0 ? false : true`, ``},
			{`($a > 0) === false`, ``},
			{`!($a > 0 && $a < 5)`, ``},
			{`!($a > 0 || $b)`, ``},
			{`!($a > 0 xor $b)`, ``},
			{`!($b = $a > 0)`, ``},
			{`!($b ?? $a > 0)`, ``},
			{`!($b ? $a > 0 : $a < 0)`, ``},
			{`!($a == 0)`, ``},
			{`!($a <=> $b)`, ``},
			{`!f($a > 0)`, ``},
			{`!($list[$a > 0])`, ``},
			{`!in_array($a, [1 < 2], true)`, ``},
			{`!empty($list['a'])`, ``},
			{`$a == true`, ``},
			{`$a != false`, ``},
			{`'!($a > 0)' . "!($a > 0) == false" /* !($a > 0) */`, ``},
		}
		var php, want strings.Builder
		file := filepath.Join(t.TempDir(), "negations.php")
		php.WriteString("<?php\n")
		for i, c := range cases {
			fmt.Fprintf(&php, "$r = %s;\n", c.php)
			if c.listed != "" {
				fmt.Fprintf(&want, "%s:%d: %s\n", file, i+2, c.listed)
			}
		}
		if err := os.WriteFile(file, []byte(php.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := list(t, file); got != want.String() {
			t.Errorf("got:\n%swant:\n%s", got, want.String())
		}
	})

	t.Run("the runtime has none", func(t *testing.T) {
		if got := list(t); got != "" {
			t.Errorf("opcache turns these round, so NAN gets another answer in a server than in a script.\n"+
				"Say what NAN is to do without a negation ($a > $b ? ... : ..., is_nan(), === false):\n%s", got)
		}
	})
}
