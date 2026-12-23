package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// opcache's huge code pages stay off whatever cairo.yml or -d says: they
// would remap the binary's code, Go's runtime with it, while Go's threads
// run. Cairo moves its code itself (--huge-pages).
func TestOpcacheHugeCodePagesStayOff(t *testing.T) {
	const read = `echo var_export(ini_get("opcache.huge_code_pages"), true);`
	out, err := exec.Command(cairoBin, "php", "-d", "opcache.huge_code_pages=1", "-r", read).CombinedOutput()
	if got := strings.TrimSpace(string(out)); err != nil || (got != `'0'` && got != `false`) {
		t.Errorf("cairo php -d opcache.huge_code_pages=1: %s, %v; want it off", out, err)
	}
	dir := t.TempDir()
	files := map[string]string{
		"server.php": `<?php
$app = new Cairo\App();
$app->http(getenv('CAIRO_HTTP'))->get('/', fn () => Cairo\Http\Response::text(var_export(ini_get('opcache.huge_code_pages'), true)));
return $app;
`,
		"cairo.yml": "cairo: \"0.19\"\nini:\n  opcache.huge_code_pages: 1\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	addr := freeAddr()
	startIn(t, dir, addr, nil, "server.php")
	if _, got := body(t, "http://"+addr+"/"); string(got) != `'0'` && string(got) != `false` {
		t.Errorf("a server whose cairo.yml turns them on: %s; want them off", got)
	}
}
