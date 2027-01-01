package test

import (
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cairophp/cairo/internal/wire"
)

// headApp answers what a handler reads of its request's headers, one by one
// and all together, once another request had the thread.
const headApp = `<?php
use Cairo\Http\Request;
use Cairo\Http\Response;

$app = new Cairo\App();
$http = $app->http(getenv('CAIRO_HTTP'));
$http->get('/', function (Request $req): Response {
    Cairo\sleep(0.02);
    return Response::json([
        $req->header('X-Name'), $req->header('x-name'), $req->header('X-NAME'),
        $req->header('X-Empty'), $req->header('X-None'), $req->header('X-Nam'), $req->header(''),
        $req->header('X-Twice'), $req->event()['headers']['X-Twice'], count($req->event()['headers']),
        $_SERVER['HTTP_X_NAME'], $_SERVER['HTTP_X_TWICE'], $_SERVER['HTTP_COOKIE'], $_SERVER['HTTP_X_EMPTY'],
    ]);
});
return $app;
`

// The headers cross packed and are read where the code asks: by a name in
// any case, the first value of several, null for one that is not there.
func TestARequestsHeadersAreItsOwn(t *testing.T) {
	file := filepath.Join(t.TempDir(), "server.php")
	if err := os.WriteFile(file, []byte(headApp), 0o600); err != nil {
		t.Fatal(err)
	}
	s := serveOnOneThread(t, file)
	failed := make(chan string, 20)
	for i := range cap(failed) {
		go func() {
			name := strings.Repeat("v", i*20+1)
			req, _ := http.NewRequest(http.MethodGet, "http://"+s.addr+"/", nil)
			req.Header = http.Header{"X-Name": {name}, "X-Empty": {""}, "X-Twice": {"a", "b"}, "Cookie": {"c=1", "d=2"},
				"User-Agent": {"test"}, "Accept-Encoding": {"identity"}}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				failed <- err.Error()
				return
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			n := `"` + name + `"`
			want := "[" + n + "," + n + "," + n + `,"",null,null,null,"a",["a","b"],6,` + n + `,"a, b","c=1; d=2",""]`
			if string(body) != want {
				failed <- "got " + string(body) + "\nwant " + want
				return
			}
			failed <- ""
		}()
	}
	for range cap(failed) {
		if f := <-failed; f != "" {
			t.Error(f)
		}
	}
}

// The functions that read packed headers are PHP's to call with any bytes:
// cut off anywhere, or with any byte changed, they are read to their end and
// no further.
func TestDamagedHeadersAreReadToTheirEnd(t *testing.T) {
	head := wire.Encode(map[string]any{"Accept": []any{"a", "bc"}, "X-Y": []any{"z"}})
	out := phpOutput(t, "", nil, "php", "-r", `
$head = hex2bin("`+hex.EncodeToString(head)+`");
if (cairo_head($head) != ["Accept" => ["a", "bc"], "X-Y" => ["z"]] || cairo_head_value($head, "x-y") !== "z") {
    exit("the whole is not read");
}
$read = function (string $bytes): void {
    foreach (cairo_head($bytes) as $values) {
    }
    foreach (["Accept", "X-Y", "", "none"] as $name) {
        $value = cairo_head_value($bytes, $name);
        if ($value !== null && !str_contains($bytes, $value)) {
            exit("read past the end: " . bin2hex($bytes));
        }
    }
    Cairo\Internal\Superglobals::build(["head" => $bytes, "path" => "/"]);
};
for ($i = 0; $i < strlen($head); $i++) {
    $read(substr($head, 0, $i));
    foreach ([0, 1, 6, 7, 8, 127, 128, 255] as $byte) {
        $changed = $head;
        $changed[$i] = chr($byte);
        $read($changed);
    }
}
echo "read";`)
	if out != "read" {
		t.Errorf("got %q", out)
	}
}
