package test

import (
	"os"
	"path/filepath"
	"testing"
)

// workingDirectory is an empty directory to start a server in, and the app
// of these tests by its whole path.
func workingDirectory(t *testing.T) (dir, app string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if app, err = filepath.Abs("testdata/working-directory"); err != nil {
		t.Fatal(err)
	}
	if app, err = filepath.EvalSymlinks(app); err != nil {
		t.Fatal(err)
	}
	return dir, app
}

// The code of a declared app works in the directory its server was started
// in, on every thread: where the server file runs, in a request, in a task
// of it and in an offload job.
func TestADeclaredAppWorksInTheDirectoryItsServerStartedIn(t *testing.T) {
	dir, app := workingDirectory(t)
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			s := serveIn(t, dir, freeAddr(), []string{filepath.Join(app, "server.php")}, "CAIRO_CONCURRENCY="+mode)
			body, err := s.fetch("/cwd")
			if err != nil {
				t.Fatal(err)
			}
			var in map[string]string
			decode(t, body, &in)
			for _, where := range []string{"file", "request", "task", "offload"} {
				if in[where] != dir {
					t.Errorf("%s: the working directory is %q, want %q", where, in[where], dir)
				}
			}
		})
	}
}

// So a relative name is the app's: a file written by one is in that
// directory, and a file required by one is the app's own, also where one of
// Cairo's own PHP files has its name.
func TestARelativeNameOfADeclaredAppIsItsOwn(t *testing.T) {
	dir, app := workingDirectory(t)
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			s := serveIn(t, dir, freeAddr(), []string{filepath.Join(app, "server.php")}, "CAIRO_CONCURRENCY="+mode)
			written, err := s.fetch("/write")
			if err != nil {
				t.Fatal(err)
			}
			if want := filepath.Join(dir, "written-in-"+mode+".txt"); written != want {
				t.Errorf("the file was written as %q, want %q", written, want)
			}
			required, err := s.fetch("/require")
			if err != nil {
				t.Fatal(err)
			}
			if want := "the app's middleware.php\n"; required != want {
				t.Errorf("require gave %q, want %q", required, want)
			}
		})
	}
}

// A script works in its own directory, as under PHP-FPM, and its shutdown
// functions run there too after the script went elsewhere: a script of
// scripts() beside other routes, one of a declared app of scripts alone, and
// one of a folder that is served with no declaration.
func TestAScriptWorksInItsOwnDirectory(t *testing.T) {
	dir, app := workingDirectory(t)
	site := filepath.Join(app, "site")
	folder := freeAddr()
	cases := []struct {
		name, addr string
		args, env  []string
	}{
		{"scripts() beside other routes", freeAddr(), []string{filepath.Join(app, "server.php")}, []string{"CAIRO_CONCURRENCY=classic"}},
		{"a declared app of scripts alone", freeAddr(), []string{filepath.Join(app, "scripts.php")}, nil},
		{"a folder", folder, []string{site, "--listen", folder}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := serveIn(t, dir, c.addr, c.args, c.env...)
			body, err := s.fetch("/index.php")
			if err != nil {
				t.Fatal(err)
			}
			if want := site + "\n" + site + "\n"; body != want {
				t.Errorf("the script and its shutdown function worked in %q, want %q", body, want)
			}
		})
	}
}

// And a relative name there is the script's directory's, also one that the
// app's own code looked at just before from the directory the server was
// started in: PHP remembers the last file it looked at by the name it was
// given, and no longer once the directory is another. The thread's first
// request and those after it, which begin with less of Cairo's own code.
func TestAScriptLooksAtTheFilesOfItsOwnDirectory(t *testing.T) {
	dir, app := workingDirectory(t)
	if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("of the server's directory\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := serveIn(t, dir, freeAddr(), []string{filepath.Join(app, "server.php")}, "CAIRO_CONCURRENCY=classic")
	for request := 1; request <= 3; request++ {
		body, err := s.fetch("/note.php")
		if err != nil {
			t.Fatal(err)
		}
		if body != "false" {
			t.Errorf("request %d: is_file('note.txt') in a script whose directory has none: %s", request, body)
		}
	}
}
