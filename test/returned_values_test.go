package test

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// returnedCases calls getenv() and the name lookups as the code that PHP's
// JIT compiles calls them: in a loop that runs long enough to be compiled,
// with nothing done with the result. Each case then makes values of the
// result's size and says whether what the function read its result from is
// still what it was.
const returnedCases = `<?php
function cairo_test_fill(int $size): array
{
    $fill = [];
    for ($i = 0; $i < 64; $i++) {
        $fill[] = [str_repeat(chr(97 + $i % 26), $size)];
    }
    return $fill;
}

function cairo_test_returned(string $case, string $given): string
{
    $kept = false;
    switch ($case) {
        case 'set by putenv':
            $value = str_repeat('v', 48);
            putenv("CAIRO_TEST_SET=$value");
            for ($i = 0; $i < 300; $i++) {
                getenv('CAIRO_TEST_SET');
            }
            $fill = cairo_test_fill(strlen($value));
            $kept = getenv('CAIRO_TEST_SET') === $value;
            break;
        case 'a CGI variable':   // $_SERVER's own string
            for ($i = 0; $i < 300; $i++) {
                getenv('HTTP_X_GIVEN');
            }
            $fill = cairo_test_fill(strlen($given));
            $kept = $_SERVER['HTTP_X_GIVEN'] === $given && getenv('HTTP_X_GIVEN') === $given;
            break;
        case 'a name':   // an address is its own name: the caller's string
            for ($i = 0; $i < 300; $i++) {
                gethostbyname($given);
            }
            $fill = cairo_test_fill(strlen($given));
            $kept = $given === '127.0.0.1' && gethostbyname($given) === '127.0.0.1';
            break;
        case 'a list of addresses':
            for ($i = 0; $i < 300; $i++) {
                gethostbynamel('localhost');
            }
            $fill = cairo_test_fill(strlen('127.0.0.1'));
            $kept = in_array('127.0.0.1', (array) gethostbynamel('localhost'), true);
            break;
    }
    return $kept && count($fill ?? []) === 64 ? "kept\n" : "changed\n";
}
`

const returnedApp = `<?php
use Cairo\Http\Request;
use Cairo\Http\Response;

require_once __DIR__ . '/cases.php';

$app = new Cairo\App();
$app->concurrency(getenv('CAIRO_TEST_MODE'));
$http = $app->http(getenv('CAIRO_HTTP'));
$http->get('/route', fn (Request $req): Response => Response::text(
    cairo_test_returned((string) $req->query('case'), (string) $req->query('given'))
));
if (getenv('CAIRO_TEST_MODE') === 'classic') {
    $http->scripts(__DIR__ . '/site');
}
return $app;
`

const returnedScript = `<?php
require_once dirname(__DIR__) . '/cases.php';
echo cairo_test_returned((string) ($_GET['case'] ?? ''), (string) ($_GET['given'] ?? ''));
`

// askReturned asks one case of returnedCases, with given as the request's
// X-Given header too, which a script has as a CGI variable.
func askReturned(base, name, given string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, base+"?"+url.Values{"case": {name}, "given": {given}}.Encode(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("X-Given", given)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	return fmt.Sprintf("%d %s", resp.StatusCode, got), err
}

// getenv(), gethostbyname() and gethostbynamel() return a value that is
// the caller's alone, as PHP's own do: PHP's optimizer has these functions
// down as returning a new value, and the code its JIT compiles lets go of
// such a result without asking who else holds it. So what they read the
// result from stays what it was: the value that putenv() set, a script's
// CGI variable, the address that was looked up as a name, and the list of
// a lookup. In a request of each mode and in a script of a folder, twice on
// one thread: the second request finds what the first one left.
func TestGetenvAndLookupsReturnValuesOfTheirOwn(t *testing.T) {
	app := t.TempDir()
	site := filepath.Join(app, "site")
	if err := os.Mkdir(site, 0o755); err != nil {
		t.Fatal(err)
	}
	// opcache leaves out a file of its last two seconds
	// (opcache.file_update_protection), and what it leaves out is not
	// compiled: these files are older.
	old := time.Now().Add(-time.Hour)
	for name, content := range map[string]string{"cases.php": returnedCases, "server.php": returnedApp, "site/index.php": returnedScript} {
		file := filepath.Join(app, name)
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, old, old); err != nil {
			t.Fatal(err)
		}
	}
	declared := func(mode, path string) func(*testing.T) string {
		return func(t *testing.T) string {
			addr := freeAddr()
			startIn(t, app, addr, []string{"CAIRO_TEST_MODE=" + mode}, "server.php", "--threads", "1")
			return "http://" + addr + path
		}
	}
	folder := func(t *testing.T) string {
		addr := freeAddr()
		return startScripts(t, addr, []string{site, "--listen", addr, "--threads", "1"}, nil) + "/index.php"
	}
	given := map[string]string{
		"set by putenv":       "",
		"a CGI variable":      strings.Repeat("g", 48),
		"a name":              "127.0.0.1",
		"a list of addresses": "",
	}
	ways := []struct {
		name  string
		start func(*testing.T) string
		cases []string
	}{
		{"fibers", declared("fibers", "/route"), []string{"set by putenv", "a name", "a list of addresses"}},
		{"isolated", declared("isolated", "/route"), []string{"set by putenv", "a name", "a list of addresses"}},
		{"classic", declared("classic", "/index.php"), []string{"set by putenv", "a CGI variable", "a name", "a list of addresses"}},
		{"a folder", folder, []string{"set by putenv", "a CGI variable", "a name", "a list of addresses"}},
	}
	for _, way := range ways {
		t.Run(way.name, func(t *testing.T) {
			base := way.start(t)
			for _, name := range way.cases {
				for range 2 {
					if got, err := askReturned(base, name, given[name]); err != nil || got != "200 kept\n" {
						t.Fatalf("%s: %q, %v, want it kept", name, got, err)
					}
				}
			}
		})
	}
}
