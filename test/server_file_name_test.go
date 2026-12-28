package test

import (
	"os"
	"path/filepath"
	"testing"
)

// A file name on Linux is bytes, not UTF-8: a server file of any name is
// found by every PHP thread.
func TestServerFileOfAnyName(t *testing.T) {
	file := filepath.Join(t.TempDir(), "caf\xe9.php")
	code := `<?php
$app = new Cairo\App();
$app->http(getenv('CAIRO_HTTP'))->get('/', fn () => Cairo\Http\Response::text(bin2hex(basename(__FILE__))));
return $app;
`
	if err := os.WriteFile(file, []byte(code), 0o600); err != nil {
		t.Skipf("this file system has no such name: %v", err)
	}
	s := serveOnOneThread(t, file)
	if got, err := s.fetch("/"); err != nil || got != "636166e92e706870" {
		t.Errorf("%q, %v", got, err)
	}
}
