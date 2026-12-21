package main

import (
	"os"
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

func inBackground(f func() error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- f() }()
	return done
}
