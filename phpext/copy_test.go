package phpext

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A folder is copied as it is, less what skip names; a link in it, and a
// folder outside the app, are refused.
func TestCopyFolder(t *testing.T) {
	app := t.TempDir()
	for name, body := range map[string]string{"ext/hello/config.m4": "x", "ext/hello/src/hello.c": "y", "ext/hello/.env": "secret"} {
		path := filepath.Join(app, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte(body), 0o644)
	}
	os.Mkdir(filepath.Join(app, "ext", "hello", ".git"), 0o755)
	dst := t.TempDir()
	dots := func(name string, d fs.DirEntry) bool { return strings.HasPrefix(d.Name(), ".") }
	if err := CopyFolder(app, "ext/hello", dst, dots); err != nil {
		t.Fatal(err)
	}
	var got []string
	filepath.WalkDir(dst, func(p string, d fs.DirEntry, err error) error {
		if rel, _ := filepath.Rel(dst, p); rel != "." {
			got = append(got, filepath.ToSlash(rel))
		}
		return err
	})
	if strings.Join(got, " ") != "config.m4 src src/hello.c" {
		t.Errorf("copied %v", got)
	}

	os.Symlink("/etc/passwd", filepath.Join(app, "ext", "hello", "passwd"))
	if err := CopyFolder(app, "ext/hello", t.TempDir(), dots); err == nil || !strings.Contains(err.Error(), "a link or a special file") {
		t.Errorf("a link was copied: %v", err)
	}
	if err := CopyFolder(filepath.Join(app, "ext"), "../ext", t.TempDir(), nil); err == nil {
		t.Error("a folder outside the app was copied")
	}
}
