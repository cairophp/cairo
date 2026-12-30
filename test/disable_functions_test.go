package test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

// hardened is what guides for a hardened php.ini give for disable_functions:
// a list that is copied widely, and the functions of other such lists whose
// work for a request Cairo does in C (a script's directory, the mode of a
// moved upload with the umask it is made of, a line for the log, a setting
// of the server's own). PHP takes a listed function away before any PHP code
// runs, Cairo's own included.
const hardened = "exec,passthru,shell_exec,system,proc_open,popen,curl_exec,curl_multi_exec,parse_ini_file,show_source," +
	"chdir,chmod,umask,error_log,ini_set,ini_restore,ini_alter"

// hardenedApp serves the declared app of these tests in mode, on one PHP
// thread, under a php.ini that disables the functions of hardened.
func hardenedApp(t *testing.T, mode string, env ...string) nonblockingServer {
	t.Helper()
	args := []string{"testdata/disable-functions/server.php", "--php-ini", hardenedINI(t, "")}
	return serveIn(t, "", freeAddr(), args, append(env, "CAIRO_CONCURRENCY="+mode)...)
}

// hardenedINI is a php.ini that disables the functions of hardened, with
// lines after it.
func hardenedINI(t *testing.T, lines string) string {
	t.Helper()
	ini := filepath.Join(t.TempDir(), "php.ini")
	if err := os.WriteFile(ini, []byte("disable_functions = "+hardened+"\n"+lines), 0o644); err != nil {
		t.Fatal(err)
	}
	return ini
}

// whatIsDisabled checks the answer of testdata/disable-functions/disabled.php:
// the setting is the server's, and no function of it is left for the app.
func whatIsDisabled(t *testing.T, body string) {
	t.Helper()
	var got map[string]any
	decode(t, body, &got)
	if want := map[string]any{"disable_functions": hardened, "left": []any{}}; !reflect.DeepEqual(got, want) {
		t.Errorf("the app's code found %v, want %v", got, want)
	}
}

// A server starts and serves an app whose php.ini disables functions: what
// Cairo's own PHP code does as a server starts calls none of that list.
func TestAnAppWithDisabledFunctionsIsServed(t *testing.T) {
	ini := hardenedINI(t, "")
	app, folder := "testdata/disable-functions", freeAddr()
	cases := []struct {
		name, addr, path string
		args, env        []string
	}{
		{"fibers", freeAddr(), "/disabled", []string{app + "/server.php", "--php-ini", ini}, []string{"CAIRO_CONCURRENCY=fibers"}},
		{"isolated", freeAddr(), "/disabled", []string{app + "/server.php", "--php-ini", ini}, []string{"CAIRO_CONCURRENCY=isolated"}},
		{"classic", freeAddr(), "/disabled", []string{app + "/server.php", "--php-ini", ini}, []string{"CAIRO_CONCURRENCY=classic"}},
		{"a script beside routes", freeAddr(), "/disabled.php", []string{app + "/server.php", "--php-ini", ini}, []string{"CAIRO_CONCURRENCY=classic"}},
		{"a folder", folder, "/disabled.php", []string{app + "/site", "--listen", folder, "--php-ini", ini}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := serveIn(t, "", c.addr, c.args, c.env...)
			body, err := s.fetch(c.path)
			if err != nil {
				t.Fatal(err)
			}
			whatIsDisabled(t, body)
		})
	}
}

// And a folder's scripts keep the deadline that php.ini gives them
// (max_execution_time) where the function that reads an ini file is
// disabled: the server has what php.ini asked for from PHP's own reading of
// it.
func TestAScriptHasPHPInisTimeWithFunctionsDisabled(t *testing.T) {
	addr := freeAddr()
	s := serveIn(t, "", addr, []string{"../examples/classic/site", "--listen", addr, "--php-ini", hardenedINI(t, "max_execution_time = 1\n")})
	begin := time.Now()
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Get("http://" + s.addr + "/spin.php")
	if err != nil {
		t.Fatalf("%v\n%s", err, s.logs.String())
	}
	resp.Body.Close()
	if took := time.Since(begin); resp.StatusCode != http.StatusGatewayTimeout || took > 2*time.Second {
		t.Errorf("a script past php.ini's time: status %d after %v, want 504 after a second\n%s", resp.StatusCode, took, s.logs.String())
	}
}

// A moved upload has the mode of a file that the app made, which the server
// gives it from the umask as it is then: with chmod() and umask() disabled,
// and under an umask that the app set as it started.
func TestAMovedUploadHasTheModeOfAFileTheAppMade(t *testing.T) {
	dir := t.TempDir()
	move := func(t *testing.T, s nonblockingServer, name string, want os.FileMode) {
		t.Helper()
		if status, body := upload(t, "http://"+s.addr+"/move?name="+name, 8); status != http.StatusOK || body != "true" {
			t.Fatalf("status %d: %s\n%s", status, body, s.logs.String())
		}
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Mode() != want {
			t.Errorf("the moved file is %v (%v), want the mode %v", info, err, want)
		}
	}
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			move(t, hardenedApp(t, mode, "CAIRO_TEST_MOVED="+dir), mode, madeMode(t, dir))
		})
	}
	t.Run("an umask of the app's", func(t *testing.T) {
		s := serveIn(t, "", freeAddr(), []string{"testdata/disable-functions/server.php"}, "CAIRO_TEST_MOVED="+dir, "CAIRO_TEST_UMASK=027")
		move(t, s, "masked", 0o640)
	})
}

// An exception that a handler does not catch is written to PHP's log with
// error_log() disabled, and its request is answered by a thread that serves
// on: in fiber and isolated mode the next request finds what the thread had
// (the app counts a thread's requests in a static, and a PHP request of
// classic mode begins at one).
func TestAnUncaughtExceptionIsLoggedWithFunctionsDisabled(t *testing.T) {
	for mode, counted := range map[string]string{"fibers": "2", "isolated": "2", "classic": "1"} {
		t.Run(mode, func(t *testing.T) {
			s := hardenedApp(t, mode)
			if first, err := s.fetch("/count"); err != nil || first != "1" {
				t.Fatalf("the first request: %q, %v", first, err)
			}
			if status := s.status("/throw", 10*time.Second); status != http.StatusInternalServerError {
				t.Errorf("the request whose handler threw: status %d, want 500", status)
			}
			if next, err := s.fetch("/count"); err != nil || next != counted {
				t.Errorf("the request after it is number %q of its thread (%v), want %s", next, err, counted)
			}
			// The line can come after the answer.
			waitUntil(t, "the exception in the log", func() bool { return strings.Contains(s.logs.String(), "thrown by the test") })
		})
	}
}

// New code reaches a running server with ini_set() disabled: that a thread
// which a reload started has opcache compare its files with the disk is the
// server's own to set.
func TestCodeIsReloadedWithFunctionsDisabled(t *testing.T) {
	app := startReload(t, "--threads", "2", "--php-ini", hardenedINI(t, ""))
	app.answers("/", "hello")
	app.greet("changed")
	if err := app.cmd.Process.Signal(syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	app.logged("php code reloaded", 1)
	for i := 0; i < 20; i++ {
		if code, body := app.get("/"); code != 200 || body != "changed" {
			t.Fatalf("after the reload: %d %q", code, body)
		}
	}
	if code, body := app.get("/offload"); code != 200 || body != "changed" {
		t.Errorf("/offload after the reload: %d %q", code, body)
	}
}

// A script of the command line runs with ini_set() and ini_restore()
// disabled, on a stack as large as its thread's, and its tasks run: the
// stack of the script's fiber is the server's own to size. PHP names the
// stack's size in the error of a recursion that never ends, and the test
// reads it there: how deep a recursion gets on a stack is the build's.
func TestAScriptRunsOnTheCommandLineWithFunctionsDisabled(t *testing.T) {
	got := runCLI(t, cliRun{args: []string{"php", "-c", hardenedINI(t, ""), "-r",
		`function r() { return array_map("r", [0])[0]; } try { r(); } catch (Error $e) { echo $e->getMessage(); } echo Cairo\await(Cairo\async(fn () => "!"));`}})
	var size int
	_, err := fmt.Sscanf(got.stdout, "Maximum call stack size of %d bytes", &size)
	if got.status != 0 || err != nil || !strings.HasSuffix(got.stdout, "!") {
		t.Fatalf("status %d, stdout %q, stderr %q; want PHP's word on the size of the stack, then !", got.status, got.stdout, got.stderr)
	}
	if size < 15<<20 {
		t.Errorf("the script's stack is %d bytes, want the thread's 16 MiB less what PHP keeps of it", size)
	}
}
