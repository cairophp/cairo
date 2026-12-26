package test

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// confined is the app of these tests under an open_basedir of its own
// folders alone: its directory and those of dirs, and nothing of the
// system's temporary directory, where Cairo keeps its own PHP files and the
// uploads it reads. It returns the app's directory, a php.ini with the
// setting and lines after it, and the setting itself.
func confined(t *testing.T, dirs []string, lines ...string) (app, ini, setting string) {
	t.Helper()
	app, err := filepath.Abs("testdata/open-basedir")
	if err != nil {
		t.Fatal(err)
	}
	if app, err = filepath.EvalSymlinks(app); err != nil {
		t.Fatal(err)
	}
	setting = strings.Join(append([]string{app}, dirs...), ":")
	ini = filepath.Join(t.TempDir(), "php.ini")
	text := "open_basedir=\"" + setting + "\"\n" + strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(ini, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return app, ini, setting
}

// outsidePHP is the environment that names a PHP file outside the setting.
func outsidePHP(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "outside.php")
	if err := os.WriteFile(file, []byte("<?php return 'outside';\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return "CAIRO_TEST_OUTSIDE=" + file
}

// linkedDir is a link to a directory, both outside the setting.
func linkedDir(t *testing.T) string {
	t.Helper()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	return link
}

// whatConfinedCodeFinds checks the answer of testdata/open-basedir/confined.php.
func whatConfinedCodeFinds(t *testing.T, body, setting string) {
	t.Helper()
	var got map[string]any
	decode(t, body, &got)
	want := map[string]any{
		"open_basedir":            setting,
		"loads a class of Cairo":  true,
		"reads a file outside":    false,
		"includes a file outside": false,
		"reads a file of Cairo":   false,
		"sees a file of Cairo":    false,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("under the setting the code found %v, want %v", got, want)
	}
}

// A server runs an app whose open_basedir lists the app's folders alone:
// Cairo's own PHP files are loaded from where the engine wrote them, those
// that a first use loads too, and the setting holds the app's code as
// before.
func TestAnAppConfinedToItsFoldersIsServed(t *testing.T) {
	app, ini, setting := confined(t, nil)
	server, folder := filepath.Join(app, "server.php"), freeAddr()
	cases := []struct {
		name, addr, path string
		args, env        []string
	}{
		{"fibers", freeAddr(), "/confined", []string{server, "--php-ini", ini}, []string{"CAIRO_CONCURRENCY=fibers"}},
		{"isolated", freeAddr(), "/confined", []string{server, "--php-ini", ini}, []string{"CAIRO_CONCURRENCY=isolated"}},
		{"classic", freeAddr(), "/confined", []string{server, "--php-ini", ini}, []string{"CAIRO_CONCURRENCY=classic"}},
		{"a folder", folder, "/confined.php", []string{filepath.Join(app, "site"), "--listen", folder, "--php-ini", ini}, nil},
		{"a temporary directory behind a link", freeAddr(), "/confined", []string{server, "--php-ini", ini}, []string{"TMPDIR=" + linkedDir(t)}},
		{"an app that sets it as it starts", freeAddr(), "/confined", []string{server}, []string{"CAIRO_TEST_SET_BASEDIR=1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := serveIn(t, "", c.addr, c.args, append(c.env, outsidePHP(t))...)
			body, err := s.fetch(c.path)
			if err != nil {
				t.Fatal(err)
			}
			whatConfinedCodeFinds(t, body, setting)
			metNoRestriction(t, s)
		})
	}
}

// metNoRestriction fails when the server's log names the setting: nothing
// that Cairo's own code does is refused under it, and what the tests' code
// tries outside it is tried quietly.
func metNoRestriction(t *testing.T, s nonblockingServer) {
	t.Helper()
	if logs := s.logs.String(); strings.Contains(logs, "open_basedir restriction") {
		t.Errorf("the setting refused something of the server's own:\n%s", logs)
	}
}

// A folder's scripts have the deadline that php.ini gives them
// (max_execution_time) under such a setting too: the server has what php.ini
// asked for from PHP's own reading of it, and reads no file for it.
func TestAConfinedScriptHasPHPInisTime(t *testing.T) {
	app, ini, _ := confined(t, nil, "max_execution_time = 1")
	addr := freeAddr()
	s := serveIn(t, "", addr, []string{filepath.Join(app, "site"), "--listen", addr, "--php-ini", ini})
	begin := time.Now()
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Get("http://" + s.addr + "/slow.php")
	if err != nil {
		t.Fatalf("%v\n%s", err, s.logs.String())
	}
	resp.Body.Close()
	if took := time.Since(begin); resp.StatusCode != http.StatusGatewayTimeout || took > 2*time.Second {
		t.Errorf("a script past php.ini's time: status %d after %v, want 504 after a second\n%s", resp.StatusCode, took, s.logs.String())
	}
	metNoRestriction(t, s)
}

// And `cairo php` runs a script under such a setting.
func TestAScriptConfinedToItsFolderRunsOnTheCommandLine(t *testing.T) {
	app, ini, setting := confined(t, nil)
	cmd := exec.Command(cairoBin, "php", "-c", ini, filepath.Join(app, "cli.php"))
	cmd.Env = append(os.Environ(), outsidePHP(t))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	whatConfinedCodeFinds(t, string(out), setting)
}

// madeMode is the mode of a file that a program makes in dir with no mode
// of its own in mind: what the umask leaves of 0666.
func madeMode(t *testing.T, dir string) os.FileMode {
	t.Helper()
	made := filepath.Join(dir, "made")
	if err := os.WriteFile(made, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(made)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode()
}

// movedUpload posts an upload to the app's /move, which tries how with it,
// and returns the answer and the file the upload was to be moved to.
func movedUpload(t *testing.T, s nonblockingServer, dir, how string) (map[string]any, string) {
	t.Helper()
	status, body := upload(t, "http://"+s.addr+"/move?how="+how+"&name="+how, 8)
	if status != http.StatusOK {
		t.Fatalf("%s: status %d: %s\n%s", how, status, body, s.logs.String())
	}
	var got map[string]any
	decode(t, body, &got)
	return got, filepath.Join(dir, how)
}

// The app moves an upload from where the server keeps its uploads, which
// the setting need not list, as PHP's own move_uploaded_file() moves one
// from upload_tmp_dir: the place the file goes to is what the setting is
// asked about. PHP's function and UploadedFile::moveTo() do it, and the
// file then has the mode of a file that the app made. A place outside the
// setting and a place that is not there are refused with PHP's own
// warnings, and the upload is still the request's to move.
func TestAConfinedAppMovesAnUpload(t *testing.T) {
	dir := t.TempDir()
	app, ini, _ := confined(t, []string{dir})
	mode := madeMode(t, dir)
	for _, concurrency := range []string{"fibers", "isolated", "classic"} {
		t.Run(concurrency, func(t *testing.T) {
			s := serveIn(t, "", freeAddr(), []string{filepath.Join(app, "server.php"), "--php-ini", ini},
				"CAIRO_CONCURRENCY="+concurrency, "CAIRO_TEST_MOVED="+dir, outsidePHP(t))
			for how, said := range map[string]string{
				"function": "",
				"method":   "",
				"outside":  "move_uploaded_file(): open_basedir restriction in effect.",
				"nowhere":  "move_uploaded_file(): Unable to move ",
			} {
				got, file := movedUpload(t, s, dir, how)
				if got["reads it where it is kept"] != false || got["moved"] != true || got["content"] != "xxxxxxxx" {
					t.Errorf("%s: %v", how, got)
				}
				if info, err := os.Stat(file); err != nil || info.Mode() != mode {
					t.Errorf("%s: the moved file is %v (%v), want the mode %v", how, info, err, mode)
				}
				if said == "" {
					continue
				}
				refused, _ := got["refused"].(map[string]any)
				heard, _ := refused["heard"].([]any)
				if refused["result"] != false || len(heard) == 0 || !strings.HasPrefix(heard[len(heard)-1].(string), said) {
					t.Errorf("%s: %v, want false and PHP's %q", how, got["refused"], said)
				}
			}
		})
	}
}

// What is moved from outside the setting is a file that the server wrote
// for an upload, which is Go's to say: a file that code of the app put in
// the runtime's own list of the request's uploads is not moved.
func TestAFileThatIsNoUploadIsNotMoved(t *testing.T) {
	dir := t.TempDir()
	app, ini, _ := confined(t, []string{dir})
	outside := outsidePHP(t)
	s := serveIn(t, "", freeAddr(), []string{filepath.Join(app, "server.php"), "--php-ini", ini}, "CAIRO_TEST_MOVED="+dir, outside)
	got, file := movedUpload(t, s, dir, "forged")
	if got["listed"] != true || got["moved"] != false || got["content"] != false {
		t.Errorf("%v", got)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("a file was moved to %s (%v)", file, err)
	}
	if _, err := os.Stat(strings.TrimPrefix(outside, "CAIRO_TEST_OUTSIDE=")); err != nil {
		t.Errorf("the file outside the setting: %v", err)
	}
}

// ranAt is what site/run.php found: whether the file outside the setting
// that it named ran, what the file said, and the directory the code was in
// before and after.
type ranAt struct {
	Ran                 bool
	Said, Before, After string
}

// runOutside serves the app under ini in the three ways that code comes to
// the function that runs a classic request's script, a handler of a classic
// app, a script beside its routes and a script of a folder that is served
// with no declaration, and has each name file. want tells what each finds,
// by the directory it works in.
func runOutside(t *testing.T, ini, file string, want func(dir string) ranAt) {
	t.Helper()
	app, _, _ := confined(t, nil)
	site, declared, folder := filepath.Join(app, "site"), freeAddr(), freeAddr()
	classic := []string{filepath.Join(app, "server.php"), "--php-ini", ini}
	for _, c := range []struct {
		name, addr, path, dir string
		args                  []string
	}{
		{"a handler", declared, "/run", app, classic},
		{"a script beside other routes", declared, "/run.php", site, classic},
		{"a script of a folder", folder, "/run.php", site, []string{site, "--listen", folder, "--php-ini", ini}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := serveIn(t, app, c.addr, c.args, "CAIRO_CONCURRENCY=classic", "CAIRO_TEST_SCRIPTS=1", "CAIRO_TEST_OUTSIDE="+file)
			for request := 1; request <= 2; request++ {
				body, err := s.fetch(c.path)
				if err != nil {
					t.Fatal(err)
				}
				var got ranAt
				decode(t, body, &got)
				// An app's error handler can throw at a warning: a file
				// that the setting allows runs without one.
				var php struct{ Heard []string }
				if decode(t, body, &php); got.Ran && len(php.Heard) != 0 {
					t.Errorf("request %d: PHP said %q", request, php.Heard)
				}
				if got != want(c.dir) {
					t.Errorf("request %d: the file: %+v, want %+v\n%s", request, got, want(c.dir), s.logs.String())
				}
				// The server's own choice of a script is the next request's.
				if where, err := s.fetch("/where.php"); err != nil || where != site {
					t.Errorf("request %d: a script that the server chose runs in %q (%v), want %s", request, where, err, site)
				}
			}
		})
	}
}

// whereFile is a PHP file in a directory of its own, outside the setting,
// that says which directory it runs in and goes to the one above.
func whereFile(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "where.php")
	if err := os.WriteFile(file, []byte("<?php echo getcwd(); @chdir('..');\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

// The function that runs a classic request's script takes neither the code
// that calls it itself nor the file it names anywhere that chdir() would
// not take them: under a setting that allows one file of a directory and
// not the directory, the file runs where the code is, as an included one
// does, and the code is there afterwards, wherever the file went.
func TestRunningAScriptEntersNoDirectoryOutsideTheSetting(t *testing.T) {
	file := whereFile(t)
	_, ini, _ := confined(t, []string{file})
	runOutside(t, ini, file, func(dir string) ranAt { return ranAt{true, dir, dir, dir} })
}

// A setting of "." allows the directory the code is in, whichever that is:
// a file elsewhere that the app's code names does not run, and a script
// that the server chose runs in its own directory.
func TestRunningAScriptLeavesTheSettingWhereTheCodeIs(t *testing.T) {
	ini := filepath.Join(t.TempDir(), "php.ini")
	if err := os.WriteFile(ini, []byte("open_basedir=.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runOutside(t, ini, whereFile(t), func(dir string) ranAt { return ranAt{false, "", dir, dir} })
}
