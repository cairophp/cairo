package test

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// numberedHeaders are header names that PHP keeps as integer keys of an
// array: a whole number with its sign, the longest one included.
var numberedHeaders = map[string]string{"-1": "minus-one", "7": "seven", "-9223372036854775808": "lowest"}

// numberedSeen is what a page answers that got the three headers and a form
// with the field a.
const numberedSeen = "minus-one\nseven\nlowest\nb\n"

const numberedResponseApp = `<?php
use Cairo\Http\Request;
use Cairo\Http\Response;

$app = new Cairo\App();
$http = $app->http(getenv('CAIRO_HTTP'));
$http->get('/index.php', fn (): Response => new Response(200, ['-1' => 'minus-one', '7' => 'seven', PHP_INT_MIN => 'lowest'], "ok\n"));
$http->post('/request.php', fn (Request $req): Response => new Response(200, [], implode("\n", [
    $req->header('-1') ?? 'none',
    $req->header('7') ?? 'none',
    $req->header('-9223372036854775808') ?? 'none',
    $req->form()['a'] ?? 'none',
]) . "\n"));
return $app;
`

const numberedIsolatedApp = `<?php
$app = (new Cairo\App())->concurrency('isolated');
$http = $app->http(getenv('CAIRO_HTTP'));
$http->get('/index.php', function (): void {
    require __DIR__ . '/site/index.php';
});
$http->post('/request.php', function (): void {
    require __DIR__ . '/site/request.php';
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

const numberedRequestScript = `<?php
foreach (['HTTP__1', 'HTTP_7', 'HTTP__9223372036854775808'] as $name) {
    echo $_SERVER[$name] ?? 'none', "\n";
}
echo $_POST['a'] ?? 'none', "\n";
`

// numberedApps are the ways a request's headers reach an app and the app's
// reach its answer. One with no server.php is the folder site/, served as
// it is.
var numberedApps = []struct {
	name     string
	declared string
}{
	{"response", numberedResponseApp},
	{"isolated", numberedIsolatedApp},
	{"route and scripts", numberedRouteAndScriptsApp},
	{"scripts", numberedScriptsApp},
	{"folder", ""},
}

// serveNumbered writes an app into a directory of the test's, with the two
// pages in site/, and serves it there on one thread. It returns its URL.
func serveNumbered(t *testing.T, declared string) string {
	t.Helper()
	files := map[string]string{"site/index.php": numberedScript, "site/request.php": numberedRequestScript}
	if declared != "" {
		files["server.php"] = declared
	}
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
	if declared == "" {
		args = []string{"site", "--listen", addr, "--threads", "1"}
	}
	startIn(t, dir, addr, nil, args...)
	return "http://" + addr
}

// A header whose name is a whole number is an integer key in PHP's arrays.
// An answer has it under that number, with its sign, whichever way the app
// set it.
func TestAnAnswersHeaderNamedByANumber(t *testing.T) {
	for _, app := range numberedApps {
		t.Run(app.name, func(t *testing.T) {
			resp, err := http.Get(serveNumbered(t, app.declared) + "/index.php")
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

// A request's header whose name is a whole number reaches the app under
// that number, and the request's form beside it, however the app reads them.
func TestARequestsHeaderNamedByANumber(t *testing.T) {
	for _, app := range numberedApps {
		t.Run(app.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, serveNumbered(t, app.declared)+"/request.php", strings.NewReader("a=b"))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			for name, value := range numberedHeaders {
				req.Header.Set(name, value)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			seen, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusOK || string(seen) != numberedSeen {
				t.Fatalf("status %d, the app saw %q, want %q", resp.StatusCode, seen, numberedSeen)
			}
		})
	}
}
