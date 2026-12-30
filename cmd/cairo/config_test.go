package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// cairo.yml of the current directory is read only when it is a file this
// user owns: a link to the process's standard input, or a FIFO, is refused
// without reading from it.
func TestOwnProjectReadsOnlyAFileOfThisUsers(t *testing.T) {
	t.Setenv("CAIRO_CONFIG", "")
	cases := map[string]func(dir string) error{
		"a link to standard input": func(string) error { return os.Symlink("/proc/self/fd/0", "cairo.yml") },
		"a FIFO":                   func(string) error { return syscall.Mkfifo("cairo.yml", 0o600) },
	}
	for name, setUp := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			if err := setUp(dir); err != nil {
				t.Fatal(err)
			}
			done := inBackground(func() error { _, err := ownProject(); return err })
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), "not a file of this user's") {
					t.Errorf("got %v, want a refusal", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("ownProject waited on the file")
			}
		})
	}
	t.Run("the user's own file", func(t *testing.T) {
		t.Chdir(t.TempDir())
		if err := os.WriteFile("cairo.yml", []byte("cairo: \"0.19\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		p, err := ownProject()
		if err != nil || p.file == nil {
			t.Fatalf("got %v, %v; want the file", p.file, err)
		}
	})
}

// `cairo run FILE` is typed in any directory too: a cairo.yml there that
// another user could have put does not choose the php.ini and the code that
// runs before the script. The owner of the script may, who chose the code.
func TestRunReadsNoFileOfAnotherUser(t *testing.T) {
	t.Setenv("CAIRO_CONFIG", "")
	t.Setenv(foundEnv, "")
	t.Chdir(t.TempDir())
	if err := os.WriteFile("job.php", []byte("<?php\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/proc/self/fd/0", "cairo.yml"); err != nil {
		t.Fatal(err)
	}
	if _, err := runProject("", "job.php"); err == nil || !strings.Contains(err.Error(), "not a file of this user's") {
		t.Errorf("got %v, want a refusal", err)
	}
	if os.Getuid() != 0 {
		t.Skip("only root can give a file to another user")
	}
	os.Remove("cairo.yml")
	if err := os.WriteFile("cairo.yml", []byte("cairo: \"0.19\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const other, third = 65534, 65533
	for _, c := range []struct {
		yml, script int
		named, file string
		read        bool
	}{
		{yml: other, file: "job.php"},
		{yml: other, script: third, file: "job.php"},
		{yml: other, script: other, file: "job.php", read: true},
		{yml: other, file: "job.php", named: "cairo.yml", read: true},
		{yml: other, read: true},
		{script: other, file: "job.php", read: true},
	} {
		t.Setenv("CAIRO_CONFIG", "")
		if err := errors.Join(os.Chown("cairo.yml", c.yml, -1), os.Chown("job.php", c.script, -1)); err != nil {
			t.Fatal(err)
		}
		if p, err := runProject(c.named, c.file); (err == nil && p.file != nil) != c.read {
			t.Errorf("%+v: got %v, %v", c, p.file, err)
		}
	}
}

func inBackground(f func() error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- f() }()
	return done
}

// A file that cairo php found here is read again, by the PHP that its
// script starts, with the same checks: what took its place meanwhile and is
// no file of this user's is refused, as here. The kind stands for the owner,
// as above: one user cannot make a file of another's in a test. A file that
// was named is read as it is, and so is the found one after its owner
// changed it.
func TestAFoundFileIsCheckedAgainWhereItIsReadAgain(t *testing.T) {
	t.Setenv("CAIRO_CONFIG", "")
	t.Setenv(foundEnv, "")
	write := func(path, limit string) {
		t.Helper()
		next := path + ".next"
		if err := os.WriteFile(next, []byte("ini:\n  memory_limit: "+limit+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(next, path); err != nil { // a new file, as an editor saves one
			t.Fatal(err)
		}
	}
	found := func(t *testing.T) string {
		t.Helper()
		t.Setenv("CAIRO_CONFIG", "")
		t.Setenv(foundEnv, "")
		t.Chdir(t.TempDir())
		write("cairo.yml", "96M")
		if p, err := ownProject(); err != nil || p.file == nil {
			t.Fatalf("got %v, %v; want the file", p.file, err)
		}
		path := os.Getenv("CAIRO_CONFIG")
		if !filepath.IsAbs(path) || os.Getenv(foundEnv) != path {
			t.Fatalf("CAIRO_CONFIG %q, %s %q", path, foundEnv, os.Getenv(foundEnv))
		}
		return path
	}
	limit := func(p project) string {
		if p.file == nil {
			return ""
		}
		return p.file.INI["memory_limit"]
	}

	t.Run("replaced by what is no file of this user's", func(t *testing.T) {
		path := found(t)
		os.Remove(path)
		if err := os.Symlink("/proc/self/fd/0", path); err != nil {
			t.Fatal(err)
		}
		for name, read := range map[string]func() (project, error){"the binary run as PHP": namedProject, "cairo php": ownProject, "cairo serve": func() (project, error) { return loadProject("") }} {
			done := inBackground(func() error { _, err := read(); return err })
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), "not a file of this user's") {
					t.Errorf("%s: got %v, want a refusal", name, err)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s waited on the file", name)
			}
		}
	})
	t.Run("changed by its owner", func(t *testing.T) {
		path := found(t)
		write(path, "64M")
		p, err := namedProject()
		if err != nil || limit(p) != "64M" {
			t.Fatalf("got %q, %v", limit(p), err)
		}
	})
	t.Run("another file named by the script", func(t *testing.T) {
		found(t)
		named := filepath.Join(t.TempDir(), "other.yml")
		write(named, "32M")
		t.Setenv("CAIRO_CONFIG", named)
		p, err := namedProject()
		if err != nil || limit(p) != "32M" {
			t.Fatalf("got %q, %v", limit(p), err)
		}
		if os.Getenv(foundEnv) != "" {
			t.Errorf("%s stays %q for a named file", foundEnv, os.Getenv(foundEnv))
		}
	})
}
