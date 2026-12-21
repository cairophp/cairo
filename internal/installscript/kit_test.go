package installscript

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// The kit of a glibc release is unpacked only when each of its members is a
// plain file or folder in /opt/cairo/phpA.B, and with no owner or mode bit of
// the archive's beyond read, write and execute.
func TestTheKitOfAGlibcRelease(t *testing.T) {
	file := func(name string, mode int64) *tar.Header {
		return &tar.Header{Name: name, Mode: mode, Typeflag: tar.TypeReg, Uid: 4242}
	}
	good := []*tar.Header{
		{Name: "opt/cairo/php8.6/", Mode: 0o755, Typeflag: tar.TypeDir},
		file("opt/cairo/php8.6/bin/php-config", 0o755),
		file("opt/cairo/php8.6/include/php/main/php.h", 0o644),
	}
	for name, c := range map[string]struct {
		members  []*tar.Header
		unpacked bool
	}{
		"PHP's folder":         {good, true},
		"a file elsewhere":     {append(good, file("etc/cron.d/x", 0o644)), false},
		"a name with ..":       {append(good, file("opt/cairo/php8.6/../../../etc/x", 0o644)), false},
		"a link":               {append(good, &tar.Header{Name: "opt/cairo/php8.6/lib", Typeflag: tar.TypeSymlink, Linkname: "/etc", Mode: 0o777}), false},
		"a setuid file":        {append(good, file("opt/cairo/php8.6/bin/x", 0o4755)), false},
		"another folder first": {append([]*tar.Header{file("opt/cairo/x", 0o644)}, good...), false},
		"a folder of no PHP":   {[]*tar.Header{file("opt/cairo/phpx/y", 0o644)}, false},
	} {
		m := newMachine(t, true)
		m.gnuRelease("v0.19.0", kit(t, c.members))
		out, ok := m.install("CAIRO_VERSION=v0.19.0", "CAIRO_LIBC=gnu", "FAKE_SIGNED_IN=1", "FAKE_ATTESTED="+commit)
		root := filepath.Join(m.root, "root")
		info, err := os.Stat(filepath.Join(root, "opt/cairo/php8.6/bin/php-config"))
		switch {
		case c.unpacked && (!ok || err != nil):
			t.Errorf("%s: not unpacked (%v, %v):\n%s", name, ok, err, out)
		case c.unpacked && info.Mode()&os.ModeSetuid != 0:
			t.Errorf("%s: unpacked with the archive's mode %v", name, info.Mode())
		case !c.unpacked && (ok || !strings.Contains(out, "nothing of it was unpacked")):
			t.Errorf("%s: installed (%v):\n%s", name, ok, out)
		case !c.unpacked:
			if entries, _ := os.ReadDir(root); len(entries) != 0 {
				t.Errorf("%s: something was unpacked: %v", name, entries)
			}
		}
	}
}

// kit is a gzipped tar of these members, each file holding a line.
func kit(t *testing.T, members []*tar.Header) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for _, h := range members {
		body := []byte{}
		if h.Typeflag == tar.TypeReg {
			body = []byte("x\n")
			h.Size = int64(len(body))
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// gnuRelease puts a glibc release with its kit on the machine's GitHub, with
// its SHA256SUMS and an attestation.
func (m *machine) gnuRelease(tag string, kit []byte) {
	m.t.Helper()
	dir := filepath.Join(m.root, tag)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		m.t.Fatal(err)
	}
	bin := m.asset + "-gnu"
	files := map[string][]byte{bin: []byte("#!/bin/sh\necho cairo " + tag + "\n"), bin + "-dev.tar.gz": kit}
	var sums strings.Builder
	for name, body := range files {
		sum := sha256.Sum256(body)
		sums.WriteString(hex.EncodeToString(sum[:]) + "  " + name + "\n")
	}
	files["SHA256SUMS"] = []byte(sums.String())
	files["attestation.sigstore.json"] = []byte("{}")
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			m.t.Fatal(err)
		}
	}
}

// The kit's files have the archive's modes under a umask of 022 whatever
// the caller's is: every user reads the headers and runs the tools.
func TestTheKitIsEveryUsersWhateverTheUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	m := newMachine(t, true)
	m.gnuRelease("v0.19.0", kit(t, []*tar.Header{
		{Name: "opt/cairo/php8.6/", Mode: 0o755, Typeflag: tar.TypeDir},
		{Name: "opt/cairo/php8.6/bin/php-config", Mode: 0o777, Typeflag: tar.TypeReg},
		{Name: "opt/cairo/php8.6/include/php/main/php.h", Mode: 0o644, Typeflag: tar.TypeReg},
	}))
	if out, ok := m.install("CAIRO_VERSION=v0.19.0", "CAIRO_LIBC=gnu", "FAKE_SIGNED_IN=1", "FAKE_ATTESTED="+commit); !ok {
		t.Fatalf("not installed:\n%s", out)
	}
	for name, want := range map[string]os.FileMode{
		"opt/cairo/php8.6":                        0o755,
		"opt/cairo/php8.6/bin/php-config":         0o755,
		"opt/cairo/php8.6/include/php/main/php.h": 0o644,
	} {
		if info, err := os.Stat(filepath.Join(m.root, "root", name)); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v; want %v", name, info.Mode().Perm(), err, want)
		}
	}
}

// The kit that a build made (CAIRO_TEST_KIT, its cairo-dev.tar.gz) passes
// install.sh's own rules: the release's script unpacks the release's kit.
// CI and the release run it on each glibc build.
func TestTheBuiltKit(t *testing.T) {
	path := os.Getenv("CAIRO_TEST_KIT")
	if path == "" {
		t.Skip("CAIRO_TEST_KIT names no kit")
	}
	built, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(t, true)
	m.gnuRelease("v0.19.0", built)
	if out, ok := m.install("CAIRO_VERSION=v0.19.0", "CAIRO_LIBC=gnu", "FAKE_SIGNED_IN=1", "FAKE_ATTESTED="+commit); !ok {
		t.Fatalf("install.sh refuses the kit:\n%s", out)
	}
	configs, _ := filepath.Glob(filepath.Join(m.root, "root", "opt", "cairo", "php*", "bin", "php-config"))
	if len(configs) != 1 {
		t.Fatalf("the kit unpacked %v", configs)
	}
	if info, err := os.Stat(configs[0]); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("php-config: %v, %v", info.Mode(), err)
	}
}
