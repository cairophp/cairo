package test

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A form's values reach $_POST as they came. They were once encoded for
// parse_str(), three bytes for one and in two copies: a field of 30 MiB
// then took more than PHP's memory_limit, and the thread died with every
// request it held.
func TestLargeFormFieldFitsInMemory(t *testing.T) {
	ini := filepath.Join(t.TempDir(), "php.ini")
	if err := os.WriteFile(ini, []byte("post_max_size=64M\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := serveOnOneThread(t, "../examples/isolated/server.php", "CAIRO_PHP_INI="+ini)
	const size = 30 << 20
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	w, _ := mw.CreateFormField("big")
	_, _ = w.Write(bytes.Repeat([]byte("%"), size))
	_ = mw.Close()
	resp, err := http.Post("http://"+s.addr+"/field-length", mw.FormDataContentType(), &body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || strings.TrimSpace(string(got)) != "31457280" {
		t.Fatalf("status %d, body %q, want the field's 31457280 bytes\n%s", resp.StatusCode, got, s.logs.String())
	}
}
