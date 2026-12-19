package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cairophp/cairo/phpext"
)

// sources leaves each source where docker-php-ext-install builds one, with
// its config.m4 at the top, and checks it as fetch does.
func TestSourcesPlacesEachSource(t *testing.T) {
	m4 := "PHP_ARG_ENABLE([mailparse], [whether], [AS_HELP_STRING([--enable-mailparse], [x])])\n"
	archive := tgz(t, map[string]string{"package.xml": "<package/>", "mailparse-3.2.2/config.m4": m4})
	sum := sha256.Sum256(archive)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(archive) }))
	defer srv.Close()
	client := phpext.Client()
	client.Transport = to{srv}

	app := t.TempDir()
	os.MkdirAll(filepath.Join(app, "ext", "hello"), 0o755)
	write(t, filepath.Join(app, "ext", "hello", "config.m4"), "PHP_ARG_ENABLE([hello], [whether], [x])\n")
	into := t.TempDir()
	os.Mkdir(filepath.Join(into, "soap"), 0o755)
	f := fetcher{ctx: context.Background(), client: client, lockDir: app, phpVersion: "8.4.1"}
	f.out = t.TempDir()
	pecl := phpext.Extension{Name: "mailparse", PECL: "mailparse-3.2.2", SHA256: hex.EncodeToString(sum[:])}
	folder := phpext.Extension{Name: "hello", Path: "ext/hello", Options: []string{"--enable-hello"}}
	for _, e := range []phpext.Extension{pecl, folder} {
		if err := f.place(e, into); err != nil {
			t.Fatalf("%s: %v", e.Name, err)
		}
		if _, err := os.Stat(filepath.Join(into, e.Name, "config.m4")); err != nil {
			t.Errorf("%s: %v", e.Name, err)
		}
	}
	refused := map[string]phpext.Extension{
		"there already": {Name: "soap", PECL: "soap-1.0.0", SHA256: pecl.SHA256},
		"not one that the extension's configure declares": {Name: "hi", Path: "ext/hello", Options: []string{"--with-curl"}},
	}
	for want, e := range refused {
		if err := f.place(e, into); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", e.Name, want, err)
		}
	}
}

func tgz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}
