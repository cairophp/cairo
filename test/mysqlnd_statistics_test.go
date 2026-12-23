package test

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// A server leaves mysqlnd's statistics off: they are counted under one lock
// of the process, which its PHP threads would queue for. A php.ini that
// turns them on is what counts.
func TestAServerCollectsNoMysqlndStatistics(t *testing.T) {
	site := t.TempDir()
	page := `<?php echo extension_loaded('mysqlnd') ? ini_get('mysqlnd.collect_statistics') : 'none';`
	if err := os.WriteFile(filepath.Join(site, "index.php"), []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	ini := filepath.Join(t.TempDir(), "php.ini")
	if err := os.WriteFile(ini, []byte("mysqlnd.collect_statistics=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for want, extra := range map[string][]string{"0": nil, "1": {"--php-ini", ini}} {
		addr := freeAddr()
		base := startScripts(t, addr, append([]string{site, "--listen", addr, "--threads", "1"}, extra...), nil)
		resp, err := http.Get(base + "/index.php")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(body) == "none" {
			t.Skip("this PHP has no mysqlnd")
		}
		if string(body) != want {
			t.Errorf("mysqlnd.collect_statistics with %v is %q, want %q", extra, body, want)
		}
	}
}
