package codegen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A .proto file's imports are read inside its directory and the import
// paths alone: one that names a file above them, or a link that leads out,
// is refused, and the file's text is in no error.
func TestImportsStayInsideTheirDirectories(t *testing.T) {
	top := t.TempDir()
	dir := filepath.Join(top, "protos")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := "syntax = \"proto3\"; package secret; message TheSecretIsHere {}"
	write := func(path, text string) {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(top, "secret.proto"), secret)
	if err := os.Symlink(filepath.Join(top, "secret.proto"), filepath.Join(dir, "link.proto")); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(dir, "own.proto"), "syntax = \"proto3\"; package own; message Own {}")
	for name, imp := range map[string]string{"above": "../secret.proto", "a link out": "link.proto"} {
		p := filepath.Join(dir, "x.proto")
		write(p, "syntax = \"proto3\"; package x;\noption php_namespace = \"X\";\nimport \""+imp+"\";\nmessage M {}")
		_, err := Generate([]string{p}, Options{})
		if err == nil {
			t.Errorf("%s: an import outside the directory was read", name)
		} else if strings.Contains(err.Error(), "TheSecretIsHere") {
			t.Errorf("%s: the error shows the file: %v", name, err)
		}
	}
	p := filepath.Join(dir, "x.proto")
	write(p, "syntax = \"proto3\"; package x;\noption php_namespace = \"X\";\nimport \"own.proto\";\nmessage M { own.Own o = 1; }")
	if _, err := Generate([]string{p}, Options{}); err != nil {
		t.Errorf("an import inside the directory: %v", err)
	}
}
