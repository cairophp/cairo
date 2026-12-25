package test

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// numberedHeaders are header names that PHP keeps as integer keys of an
// array: a whole number with its sign, the longest one included.
var numberedHeaders = map[string]string{"-1": "minus-one", "7": "seven", "-9223372036854775808": "lowest"}

const numberedResponseApp = `<?php
use Cairo\Http\Response;

$app = new Cairo\App();
$http = $app->http(getenv('CAIRO_HTTP'));
$http->get('/index.php', fn (): Response => new Response(200, ['-1' => 'minus-one', '7' => 'seven', PHP_INT_MIN => 'lowest'], "ok\n"));
return $app;
`

const numberedIsolatedApp = `<?php
$app = (new Cairo\App())->concurrency('isolated');
$http = $app->http(getenv('CAIRO_HTTP'));
$http->get('/index.php', function (): void {
    require __DIR__ . '/site/index.php';
});
return $app;
`

// A route beside scripts() has the scripts served through Cairo's PHP code.
const numberedRouteAndScriptsApp = `<?php
use Cairo\Http\Response;

$app = (new Cairo\App())->concurrency('classic');
$http = $app->http(getenv('CAIRO_HTTP'));
$http->get('/route', fn (): Response => new Response(200, [], "route\n"));
$http->scripts(__DIR__ . '/site');
return $app;
`

const numberedScriptsApp = `<?php
$app = (new Cairo\App())->concurrency('classic');
$http = $app->http(getenv('CAIRO_HTTP'));
$http->scripts(__DIR__ . '/site');
return $app;
`

const numberedScript = `<?php
header('-1: minus-one');
header('7: seven');
header('-9223372036854775808: lowest');
echo "ok\n";
`

// numberedApps are the ways an app's headers reach its answer. One with no
// server.php is the folder site/, served as it is.
var numberedApps = []struct {
	name  string
	files map[string]string
}{
	{"response", map[string]string{"server.php": numberedResponseApp}},
	{"isolated", map[string]string{"server.php": numberedIsolatedApp, "site/index.php": numberedScript}},
	{"route and scripts", map[string]string{"server.php": numberedRouteAndScriptsApp, "site/index.php": numberedScript}},
	{"scripts", map[string]string{"server.php": numberedScriptsApp, "site/index.php": numberedScript}},
	{"folder", map[string]string{"site/index.php": numberedScript}},
}

// serveNumbered writes files into a directory of the test's and serves the
// app there on one thread. It returns the URL of its page.
func serveNumbered(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	addr := freeAddr()
	args := []string{"server.php", "--threads", "1"}
	if _, declared := files["server.php"]; !declared {
		args = []string{"site", "--listen", addr, "--threads", "1"}
	}
	startIn(t, dir, addr, nil, args...)
	return "http://" + addr + "/index.php"
}

// A header whose name is a whole number is an integer key in PHP's arrays.
// An answer has it under that number, with its sign, whichever way the app
// set it.
func TestAnAnswersHeaderNamedByANumber(t *testing.T) {
	for _, app := range numberedApps {
		t.Run(app.name, func(t *testing.T) {
			resp, err := http.Get(serveNumbered(t, app.files))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status %d", resp.StatusCode)
			}
			for name, want := range numberedHeaders {
				if got := resp.Header.Values(name); len(got) != 1 || got[0] != want {
					t.Errorf("header %s: got %q, want %q", name, got, want)
				}
			}
		})
	}
}
