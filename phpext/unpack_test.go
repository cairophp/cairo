package phpext

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type item struct {
	name, body string
	typ        byte // tar's type; 0 for a file
	link       string
	mode       int64
}

func writeTgz(t *testing.T, items []item) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, it := range items {
		h := &tar.Header{Name: it.name, Mode: 0o644, Size: int64(len(it.body)), Typeflag: tar.TypeReg, Linkname: it.link}
		if it.mode != 0 {
			h.Mode = it.mode
		}
		if it.typ != 0 {
			h.Typeflag = it.typ
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			tw.Write([]byte(it.body))
		}
	}
	tw.Close()
	gz.Close()
	file := filepath.Join(t.TempDir(), "a.tgz")
	os.WriteFile(file, buf.Bytes(), 0o644)
	return file
}

func writeZip(t *testing.T, items []item) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, it := range items {
		h := &zip.FileHeader{Name: it.name, Method: zip.Deflate}
		mode := os.FileMode(0o644)
		if it.mode != 0 {
			mode = os.FileMode(it.mode)
		}
		if it.typ == tar.TypeSymlink {
			mode = os.ModeSymlink | 0o777
		}
		h.SetMode(mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(it.body + it.link))
	}
	zw.Close()
	file := filepath.Join(t.TempDir(), "a.zip")
	os.WriteFile(file, buf.Bytes(), 0o644)
	return file
}

var source = []item{
	{name: "phpredis-a56db95/", typ: tar.TypeDir},
	{name: "phpredis-a56db95/config.m4", body: "PHP_ARG_ENABLE(redis, x, y)"},
	{name: "phpredis-a56db95/redis.c", body: "int x;"},
	{name: "phpredis-a56db95/build/gen.sh", body: "#!/bin/sh", mode: 0o755},
}

func TestUnpackLeavesOutTheTopFolder(t *testing.T) {
	for name, file := range map[string]string{"tgz": writeTgz(t, source), "zip": writeZip(t, source[1:])} {
		dir := t.TempDir()
		files, err := Unpack(file, dir, DefaultLimits)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want := []string{"build/gen.sh", "config.m4", "redis.c"}
		if !reflect.DeepEqual(files, want) {
			t.Errorf("%s: %v, want %v", name, files, want)
		}
		st, err := os.Stat(filepath.Join(dir, "build/gen.sh"))
		if err != nil || st.Mode().Perm()&0o100 == 0 {
			t.Errorf("%s: the script is not executable (%v)", name, err)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "redis.c")); string(b) != "int x;" {
			t.Errorf("%s: %q", name, b)
		}
	}
}

func TestUnpackKeepsPECLsLayout(t *testing.T) {
	file := writeTgz(t, []item{{name: "package.xml", body: "<package/>"}, {name: "apcu-5.1.28/config.m4", body: "x"}})
	files, err := Unpack(file, t.TempDir(), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"apcu-5.1.28/config.m4", "package.xml"}; !reflect.DeepEqual(files, want) {
		t.Errorf("%v, want %v", files, want)
	}
}

func TestUnpackRefuses(t *testing.T) {
	small := Limits{Files: 3, Bytes: 10, File: 6}
	tests := map[string]struct {
		items []item
		lim   Limits
	}{
		"a path above":          {items: []item{{name: "x/../../evil", body: "x"}}},
		"an absolute path":      {items: []item{{name: "/etc/evil", body: "x"}}},
		"a symlink":             {items: []item{{name: "a/link", typ: tar.TypeSymlink, link: "/etc/passwd"}}},
		"a hard link":           {items: []item{{name: "a/f", body: "x"}, {name: "a/link", typ: tar.TypeLink, link: "a/f"}}},
		"a device":              {items: []item{{name: "a/dev", typ: tar.TypeChar}}},
		"a fifo":                {items: []item{{name: "a/fifo", typ: tar.TypeFifo}}},
		"a name twice":          {items: []item{{name: "a/f", body: "x"}, {name: "a/f", body: "y"}}},
		"a backslash":           {items: []item{{name: `a\..\..\evil`, body: "x"}}},
		"too many entries":      {items: []item{{name: "a/1", body: "1"}, {name: "a/2", body: "2"}, {name: "a/3", body: "3"}, {name: "a/4", body: "4"}}, lim: small},
		"a file past the limit": {items: []item{{name: "a/big", body: "1234567"}}, lim: small},
		"too many bytes":        {items: []item{{name: "a/1", body: "123456"}, {name: "a/2", body: "123456"}}, lim: small},
	}
	for name, tt := range tests {
		lim := tt.lim
		if lim == (Limits{}) {
			lim = DefaultLimits
		}
		file := writeTgz(t, tt.items)
		if _, err := Unpack(file, t.TempDir(), lim); err == nil {
			t.Errorf("tgz, %s: taken", name)
		}
		if name == "a hard link" || name == "a device" || name == "a fifo" || name == "a name twice" {
			continue // a .zip has no such entries
		}
		file = writeZip(t, tt.items)
		if _, err := Unpack(file, t.TempDir(), lim); err == nil {
			t.Errorf("zip, %s: taken", name)
		}
	}
}

func TestUnpackNeedsAnEmptyFolder(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "there"), nil, 0o644)
	if _, err := Unpack(writeTgz(t, source), dir, DefaultLimits); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Fatalf("got %v", err)
	}
}

func TestUnpackRefusesWhatIsNoArchive(t *testing.T) {
	file := filepath.Join(t.TempDir(), "x")
	os.WriteFile(file, []byte("<html>not found</html>"), 0o644)
	if _, err := Unpack(file, t.TempDir(), DefaultLimits); err == nil {
		t.Fatal("taken")
	}
}

// An archive past the limit on its bytes is refused before a file of it is
// written, by what its entries say of their sizes.
func TestUnpackWritesNothingOfAnArchivePastTheLimit(t *testing.T) {
	items := []item{{name: "a/1", body: "123456"}, {name: "a/2", body: "123456"}}
	for kind, file := range map[string]string{"tgz": writeTgz(t, items), "zip": writeZip(t, items)} {
		dir := t.TempDir()
		if _, err := Unpack(file, dir, Limits{Files: 3, Bytes: 10, File: 6}); err == nil {
			t.Errorf("%s: taken", kind)
		}
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Errorf("%s: %d entries were written before the refusal", kind, len(left))
		}
	}
}

// What is decompressed is bounded whatever the entries are: pax headers are
// no entries, and megabytes of them are a few bytes of gzip.
func TestUnpackBoundsWhatItDecompresses(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for i := 0; i < 4096; i++ {
		h := &tar.Header{Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "x"}}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
	}
	tw.WriteHeader(&tar.Header{Name: "a/config.m4", Mode: 0o644, Size: 1, Typeflag: tar.TypeReg})
	tw.Write([]byte("x"))
	tw.Close()
	gz.Close()
	file := filepath.Join(t.TempDir(), "a.tgz")
	os.WriteFile(file, buf.Bytes(), 0o644)
	if _, err := Unpack(file, t.TempDir(), Limits{Files: 3, Bytes: 10, File: 6}); err == nil || !strings.Contains(err.Error(), "decompressed") {
		t.Errorf("4 MiB of pax headers around one byte: %v", err)
	}
	if _, err := Unpack(file, t.TempDir(), DefaultLimits); err != nil {
		t.Errorf("the same archive within the default limits: %v", err)
	}
}
