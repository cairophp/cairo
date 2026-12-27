package test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// hardening has the names that guides for a hardened php.ini and the presets
// of hosting panels put in disable_functions (OWASP's PHP Configuration Cheat
// Sheet is one of the guides).
var hardening = strings.Fields(`
	apache_setenv chdir chgrp chmod chown chroot curl_exec curl_multi_exec dbase_open dl error_log exec
	highlight_file imap_open ini_alter ini_restore ini_set link mkdir move_uploaded_file openlog
	parse_ini_file passthru pcntl_alarm pcntl_exec pcntl_fork pcntl_get_last_error pcntl_getpriority
	pcntl_setpriority pcntl_signal pcntl_signal_dispatch pcntl_sigprocmask pcntl_sigtimedwait
	pcntl_sigwaitinfo pcntl_strerror pcntl_wait pcntl_waitpid pcntl_wexitstatus pcntl_wifcontinued
	pcntl_wifexited pcntl_wifsignaled pcntl_wifstopped pcntl_wstopsig pcntl_wtermsig phpinfo popen
	posix_mkfifo proc_close proc_get_status proc_nice proc_open proc_terminate putenv readlink rename
	rmdir shell_exec show_source symlink syslog system`)

// phpCalls runs scripts/php-calls.php over files, or over the runtime's PHP
// files with none, and returns its lines: who calls each function. With no
// php.ini: a function that the machine's php.ini disables would change what
// the script is told.
func phpCalls(t *testing.T, files ...string) (string, map[string]string) {
	t.Helper()
	script, err := filepath.Abs("../scripts/php-calls.php")
	if err != nil {
		t.Fatal(err)
	}
	got := runCLI(t, cliRun{args: append([]string{"php", "-n", script}, files...)})
	if got.status != 0 || got.stderr != "" {
		t.Fatalf("status %d, stderr %q, stdout %q", got.status, got.stderr, got.stdout)
	}
	by := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n") {
		function, callers, _ := strings.Cut(line, "\t")
		by[function] = callers
	}
	return got.stdout, by
}

// scripts/php-calls.php lists the functions that PHP files call, each with
// who calls it: a file of its own for each case, so a line names its case.
func TestTheFunctionsThatPHPFilesCallAreListed(t *testing.T) {
	cases := []struct {
		php   string
		calls []string
	}{
		{`chmod($to, 0644);`, []string{"chmod"}},
		{`$old = \ini_set('precision', '17');`, []string{"ini_set"}},
		{`@\ERROR_LOG($line);`, []string{"error_log"}},
		{`if (!chdir(dirname($file))) { return; }`, []string{"chdir", "dirname"}},
		{`$log = syslog(...);`, []string{"syslog"}},
		{`use function ini_restore;`, []string{"ini_restore"}},
		{`use function \putenv as set; set('A=b');`, []string{"putenv"}},
		{`array_map('rmdir', $dirs);`, []string{"array_map", "rmdir"}},
		{`register_shutdown_function("\\exec", $command);`, []string{"exec", "register_shutdown_function"}},
		{`usort($rows, 'App\\byName');`, []string{"app\\byname", "usort"}},
		{`namespace App; \Lib\tidy(); sub\tidy(); tidy();`, []string{"app\\sub\\tidy", "lib\\tidy", "tidy"}},
		{`namespace App; function mine(): void {} mine(); \mine();`, []string{"mine"}},
		{`echo "$dir(" . strrev("a,b{$c}"), ')';`, []string{"strrev"}},
		{`usort($rows, "$by," . 'byName');`, []string{"usort"}},

		{`$files->chown($to, 0); $files?->readlink($from);`, nil},
		{`Files::mkdir($dir); static::link($a, $b);`, nil},
		{`$link = new Link($url);`, nil},
		{`function rename(string $from, string $to): bool { return true; } function &proc_nice(): array { return []; } rename('a', 'b'); proc_nice();`, nil},
		{`#[Attribute, Target(1)] final class Marked { public function system(): void {} }`, nil},
		{`$headers = ['link' => $url, 'system' => true]; $url = $headers['link'];`, nil},
		{`$rename = fn (string $exec): string => $exec;`, nil},
		{`$text = 'chgrp($to) or ini_alter' . "passthru $to"; // openlog($line)`, nil},
		{`if (function_exists('proc_open') && is_callable('popen')) { return; }`, []string{"function_exists", "is_callable"}},
	}
	dir := t.TempDir()
	files := make([]string, len(cases))
	for i, c := range cases {
		files[i] = filepath.Join(dir, fmt.Sprintf("case-%02d.php", i))
		if err := os.WriteFile(files[i], []byte("<?php\n"+c.php+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, by := phpCalls(t, files...)
	for i, c := range cases {
		var got []string
		for function, callers := range by {
			if strings.Contains(callers, files[i]) {
				got = append(got, function)
			}
		}
		sort.Strings(got)
		if !reflect.DeepEqual(got, c.calls) {
			t.Errorf("%s\ncalls %q, want %q", c.php, got, c.calls)
		}
	}

	t.Run("a call is its class's", func(t *testing.T) {
		file := filepath.Join(dir, "mailer.php")
		php := "<?php\nnamespace App\\Mail;\nfinal class Mailer { public function &sent(): array { return []; } public function send(string $at): bool { $to = \"$at}\" . \"$at}\"; return mail($to, 'b', 'c') && $this->log(new class { public function at(): int { return time(); } }); } }\nfunction now(): int { return hrtime(true); }\n"
		if err := os.WriteFile(file, []byte(php), 0o600); err != nil {
			t.Fatal(err)
		}
		out, _ := phpCalls(t, file)
		if want := "hrtime\t" + file + "\nmail\tApp\\Mail\\Mailer\ntime\tApp\\Mail\\Mailer\n"; out != want {
			t.Errorf("got:\n%swant:\n%s", out, want)
		}
	})
}

// A server names at its start the functions of php.ini's disable_functions
// that Cairo's own PHP code calls, from a list that is compiled in
// (internal/sapi/php_calls.txt): `make stubs` writes it.
func TestTheListOfCairosPHPCallsIsFresh(t *testing.T) {
	want, err := os.ReadFile("../internal/sapi/php_calls.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := phpCalls(t); got != string(want) {
		t.Errorf("internal/sapi/php_calls.txt is stale: run `make stubs`. The runtime's PHP files call:\n%s", got)
	}
}

// PHP takes a function that php.ini lists in disable_functions away before
// any PHP code runs, Cairo's own included: where a server's php.ini lists
// one, a line of the runtime that calls it ends with "Call to undefined
// function". Of the names that hardening lists, the runtime's PHP calls one:
// move_uploaded_file() behind UploadedFile::moveTo(), which is that function
// under another name and fails as it does where it is disabled.
func TestCairosPHPCallsNoFunctionThatHardeningDisables(t *testing.T) {
	_, by := phpCalls(t)
	got := map[string]string{}
	for _, function := range hardening {
		if callers, called := by[function]; called {
			got[function] = callers
		}
	}
	if want := map[string]string{"move_uploaded_file": `Cairo\Http\UploadedFile`}; !reflect.DeepEqual(got, want) {
		t.Errorf("where php.ini lists one of these in disable_functions, the runtime's own line ends with\n"+
			"\"Call to undefined function\". Give the runtime a function in C with that one meaning, as\n"+
			"cairo_log() is for error_log(). Called: %q, want %q", got, want)
	}
}
