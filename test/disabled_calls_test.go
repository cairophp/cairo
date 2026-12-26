package test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// PHP takes a function that php.ini lists in disable_functions away before
// any PHP code runs, Cairo's own included: where a server's php.ini lists
// one, a line of the runtime that calls it ends with "Call to undefined
// function". scripts/disabled-calls.php has the names that guides for a
// hardened php.ini list and shows where PHP files name one. The runtime's
// PHP names one: move_uploaded_file() behind UploadedFile::moveTo(), which is
// that function under another name and fails as it does where it is disabled.
func TestCairosPHPCallsNoFunctionThatHardeningDisables(t *testing.T) {
	script, err := filepath.Abs("../scripts/disabled-calls.php")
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

	t.Run("the script lists where a file names one", func(t *testing.T) {
		cases := []struct{ php, listed string }{
			{`chmod($to, 0644);`, `chmod`},
			{`$old = \ini_set('precision', '17');`, `ini_set`},
			{`@\ERROR_LOG($line);`, `error_log`},
			{`if (!chdir(dirname($file))) { return; }`, `chdir`},
			{`$log = error_log(...);`, `error_log`},
			{`use function ini_restore;`, `ini_restore`},
			{`use function \putenv as set;`, `putenv`},
			{`array_map('rmdir', $dirs);`, `rmdir`},
			{`register_shutdown_function("\\exec", $command);`, `exec`},

			{`$files->chmod($to, 0644);`, ``},
			{`$files?->rename($from, $to);`, ``},
			{`Files::mkdir($dir); static::link($a, $b);`, ``},
			{`$link = new Link($url);`, ``},
			{`function rename(string $from, string $to): bool { return true; }`, ``},
			{`\Cairo\Internal\chmod($to, 0644);`, ``},
			{`cairo_log($line); ini_get('precision'); chmod_later($to);`, ``},
			{`$headers = ['link' => $url, 'system' => true];`, ``},
			{`$url = $headers['link'];`, ``},
			{`send(link: $url);`, ``},
			{`$rename = fn (string $exec): string => $exec;`, ``},
			{`$text = 'chmod($to) or ini_set' . "exec $to"; // error_log($line)`, ``},
		}
		var php, want strings.Builder
		file := filepath.Join(t.TempDir(), "calls.php")
		php.WriteString("<?php\n")
		for i, c := range cases {
			php.WriteString(c.php + "\n")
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

	t.Run("the runtime names the one that is the app's own call", func(t *testing.T) {
		got := regexp.MustCompile(`:\d+: `).ReplaceAllString(list(t), ": ")
		if want := "php/uploaded_file.php: move_uploaded_file\n"; got != want {
			t.Errorf("where php.ini lists one of these in disable_functions, the runtime's own line ends with\n"+
				"\"Call to undefined function\". Give the runtime a function in C with that one meaning, as\n"+
				"cairo_log() is for error_log(). Named:\n%swant:\n%s", got, want)
		}
	})
}
