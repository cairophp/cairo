package test

import (
	"encoding/json"
	"strings"
	"testing"
)

// A fatal error ends the script of `cairo php` as it ends one of PHP's: the
// status is 255, and the shutdown functions run with the script's globals as
// the script left them, whichever top-level code the error was in (the
// script's, a file's that it included, the code of -r), with the scheduler
// and without. A variable that was never set is no global.
func TestPHPCommandLineKeepsItsGlobalsAfterAFatalError(t *testing.T) {
	const dir = "testdata/cli-fatal/"
	code := `require "` + dir + `report.inc"; $list = [1, 2, 3]; $text = str_repeat("x", 100); ` +
		`if ($argc > 5) { $never = true; } trigger_error("the code gives up", E_USER_ERROR);`
	type report struct {
		List  []int
		Text  string
		Inner *string
		Never bool
		Lines int
	}
	cases := map[string]struct {
		run   cliRun
		inner string
	}{
		"the script":               {cliRun{args: []string{"php", dir + "script.php"}}, ""},
		"a file it included":       {cliRun{args: []string{"php", dir + "script.php", "include"}}, "set by the included file"},
		"the code of -r":           {cliRun{args: []string{"php", "-r", code}}, ""},
		"the script, no scheduler": {cliRun{args: []string{"php", dir + "script.php"}, env: []string{"CAIRO_SCHEDULER=off"}}, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := runCLI(t, c.run)
			if got.status != 255 {
				t.Fatalf("status %d, want 255; stdout %q, stderr %q", got.status, got.stdout, got.stderr)
			}
			lines := strings.Split(strings.TrimSpace(got.stdout), "\n")
			var r report
			if err := json.Unmarshal([]byte(lines[len(lines)-1]), &r); err != nil {
				t.Fatalf("the shutdown function's line: %v; stdout %q", err, got.stdout)
			}
			inner := ""
			if r.Inner != nil {
				inner = *r.Inner
			}
			if len(r.List) != 3 || r.Text != strings.Repeat("x", 100) || inner != c.inner || r.Never || r.Lines != 2000 {
				t.Errorf("the shutdown function saw %+v (inner %q), want a list of 3, 100 x, inner %q and no $never", r, inner, c.inner)
			}
		})
	}
}
