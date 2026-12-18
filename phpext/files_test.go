package phpext

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestFilesHashIsTheFilesOnly(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	fa, err := Unpack(writeTgz(t, source), a, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	fb, err := Unpack(writeZip(t, source[1:]), b, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	ha, err := FilesHash(a, fa)
	if err != nil {
		t.Fatal(err)
	}
	hb, _ := FilesHash(b, fb)
	if ha != hb || !filesRE.MatchString(ha) {
		t.Fatalf("a .tgz and a .zip of the same files: %s and %s", ha, hb)
	}
	os.WriteFile(filepath.Join(b, "redis.c"), []byte("int y;"), 0o644)
	if hc, _ := FilesHash(b, fb); hc == ha {
		t.Fatal("a changed file has the same hash")
	}
}

func TestSourceDir(t *testing.T) {
	file := &fstest.MapFile{Data: []byte("x")}
	tests := []struct {
		name string
		fs   fstest.MapFS
		want string
	}{
		{"at the top", fstest.MapFS{"config.m4": file}, "."},
		{"config0.m4", fstest.MapFS{"config0.m4": file}, "."},
		{"PECL", fstest.MapFS{"package.xml": file, "apcu-5.1.28/config.m4": file}, "apcu-5.1.28"},
		{"PECL, a level down", fstest.MapFS{"package.xml": file, "xhprof-2.3.10/extension/config.m4": file, "xhprof-2.3.10/xhprof_lib/x.php": file}, "xhprof-2.3.10/extension"},
		{"the nearest one", fstest.MapFS{"a/config.m4": file, "a/vendor/lib/config.m4": file}, "a"},
		{"build-path", fstest.MapFS{"composer.json": {Data: []byte(`{"php-ext": {"build-path": "ext"}}`)}, "ext/config.m4": file, "config.m4": file}, "ext"},
		{"build-path with the version", fstest.MapFS{"composer.json": {Data: []byte(`{"php-ext": {"build-path": "x-{version}"}}`)}, "x-1.2.3/config.m4": file}, "x-1.2.3"},
	}
	for _, tt := range tests {
		got, err := SourceDir(tt.fs, "1.2.3")
		if err != nil || got != tt.want {
			t.Errorf("%s: %q, %v; want %q", tt.name, got, err, tt.want)
		}
	}
	for name, src := range map[string]fstest.MapFS{
		"none":                    {"redis.c": file},
		"two":                     {"a/config.m4": file, "b/config.m4": file},
		"two, a level down":       {"x/a/config.m4": file, "x/b/config.m4": file},
		"three levels down":       {"x/y/z/config.m4": file},
		"build-path above":        {"composer.json": {Data: []byte(`{"php-ext": {"build-path": "../x"}}`)}, "config.m4": file},
		"build-path without one":  {"composer.json": {Data: []byte(`{"php-ext": {"build-path": "ext"}}`)}, "config.m4": file},
		"a composer.json of junk": {"composer.json": {Data: []byte(`{`)}, "config.m4": file},
	} {
		if got, err := SourceDir(src, "1.0.0"); err == nil {
			t.Errorf("%s: %q", name, got)
		}
	}
}
