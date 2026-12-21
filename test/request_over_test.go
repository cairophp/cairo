package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// \cairo_request_over() ends only the request that holds the thread's slot:
// an id of 0, which would match any holder, is refused, and the requests
// after it are answered as before.
func TestRequestOverTakesOnlyARequestsId(t *testing.T) {
	dir := t.TempDir()
	app := `<?php
use Cairo\Http\Response;

$app = (new Cairo\App())->concurrency('isolated');
$http = $app->http(getenv('CAIRO_HTTP'));
$http->get('/over/{id}', function (Cairo\Http\Request $req): Response {
    try {
        \cairo_request_over((int) $req->param('id'));
        return Response::text('taken');
    } catch (ValueError $e) {
        return Response::text('refused: ' . $e->getMessage());
    }
});
$http->get('/ok', fn (): Response => Response::text('ok'));
return $app;
`
	if err := os.WriteFile(filepath.Join(dir, "server.php"), []byte(app), 0o644); err != nil {
		t.Fatal(err)
	}
	addr := freeAddr()
	startIn(t, dir, addr, nil, "server.php", "--threads", "1")
	base := "http://" + addr
	for _, id := range []string{"0", "-1"} {
		if _, got := body(t, base+"/over/"+id); !strings.HasPrefix(string(got), "refused: ") {
			t.Errorf("cairo_request_over(%s): %q, want it refused", id, got)
		}
	}
	for i := 0; i < 3; i++ {
		if _, got := body(t, base+"/ok"); string(got) != "ok" {
			t.Fatalf("a request after them: %q", got)
		}
	}
}
