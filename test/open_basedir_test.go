package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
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
		})
	}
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
