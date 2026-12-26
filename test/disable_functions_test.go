package test

import (
	"net/http"
	"os"
	"path/filepath"
	"reflect"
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
