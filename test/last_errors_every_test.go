package test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// The app of the test of each kind of last error: a request makes one of
// each and then waits, by sleeping or by computing past its time slice, and
// another reads them.
const everyLastErrorApp = `<?php
use Cairo\Http\Request;
use Cairo\Http\Response;
use function Cairo\sleep;

function make_every_error(): void
{
    libxml_use_internal_errors(false);
    @simplexml_load_string('<mine');                                  // libxml2's own
    if (function_exists('numfmt_create')) {
        @numfmt_create('en_US', 999);                                 // intl
    }
    if (function_exists('mysqli_connect')) {
        mysqli_report(MYSQLI_REPORT_OFF);
        @mysqli_connect('127.0.0.1', 'mine', 'x', '', 1);             // mysqli's connect
    }
    if (function_exists('socket_create')) {
        @socket_connect(socket_create(AF_INET, SOCK_STREAM, SOL_TCP), '127.0.0.1', 1);   // sockets
    }
    if (function_exists('posix_kill')) {
        @posix_kill(2147483647, 0);                                   // posix: above any pid
    }
}

function every_error(): array
{
    $xml = libxml_get_last_error();
    return [
        'libxml' => $xml ? trim($xml->message) : null,
        'intl' => function_exists('intl_get_error_code') ? intl_get_error_code() : 0,
        'mysqli' => function_exists('mysqli_connect_errno') ? mysqli_connect_errno() : 0,
        'sockets' => function_exists('socket_last_error') ? socket_last_error() : 0,
        'posix' => function_exists('posix_get_last_error') ? posix_get_last_error() : 0,
    ];
}

$app = (new Cairo\App())->timeSlice(0.005)->offloadThreads(1);
if (getenv('MODE') === 'isolated') {
    $app->concurrency('isolated');
}
$http = $app->http(getenv('CAIRO_HTTP'));
$http->get('/mine/{how}', function (Request $req): Response {
    make_every_error();
    if ($req->param('how') === 'sleep') {
        sleep(0.3);
    } else {
        for ($end = hrtime(true) + 300_000_000; hrtime(true) < $end;) {
        }
    }
    return Response::text(json_encode(every_error()));
});
$http->get('/read', fn (): Response => Response::text(json_encode(every_error())));
$http->get('/job/make', function (): Response {
    Cairo\offload('make_every_error');
    return Response::text('made');
});
$http->get('/job/read', fn (): Response => Response::text(json_encode(Cairo\offload('every_error'))));
return $app;
`

// libxml2's own last error (libxml_get_last_error() where internal errors
// are off, and on PHP 8.3 always), intl's, mysqli's connect error,
// socket_last_error() and posix_get_last_error() are each request's own
// too: across a wait and a time slice that made the request give way, and
// from one offload job to the next.
func TestEveryLastErrorIsTheRequestsOwn(t *testing.T) {
	for _, mode := range []string{"fiber", "isolated"} {
		t.Run(mode, func(t *testing.T) { everyLastErrorIsTheRequestsOwn(t, mode) })
	}
}

// everyLastErrorIsTheRequestsOwn has one request make an error of each kind
// and wait while another reads (in isolated mode the other waits for the
// thread and reads after it).
func everyLastErrorIsTheRequestsOwn(t *testing.T, mode string) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "server.php"), []byte(everyLastErrorApp), 0o644); err != nil {
		t.Fatal(err)
	}
	addr := freeAddr()
	startIn(t, dir, addr, []string{"MODE=" + mode}, "server.php", "--threads", "1")
	read := func(path string) map[string]any {
		_, got := body(t, "http://"+addr+path)
		var m map[string]any
		if err := json.Unmarshal(got, &m); err != nil {
			t.Fatalf("%s: %q: %v", path, got, err)
		}
		return m
	}
	none := func(what string, m map[string]any) {
		t.Helper()
		for k, v := range m {
			if v != nil && v != float64(0) {
				t.Errorf("%s: %s is %v, want none", what, k, v)
			}
		}
	}
	none("a request on a new thread", read("/read"))
	for _, how := range []string{"sleep", "slice"} {
		var wg sync.WaitGroup
		var mine map[string]any
		wg.Add(1)
		go func() {
			defer wg.Done()
			mine = read("/mine/" + how)
		}()
		time.Sleep(100 * time.Millisecond)
		none(how+": a request while another waits", read("/read"))
		wg.Wait()
		if mine["libxml"] == nil {
			t.Errorf("%s: the request lost its own libxml2 error: %v", how, mine)
		}
		for _, k := range []string{"intl", "mysqli", "sockets", "posix"} {
			if mine[k] == float64(0) {
				t.Errorf("%s: the request lost its own %s error: %v", how, k, mine)
			}
		}
		none(how+": a request after it", read("/read"))
	}
	if _, got := body(t, "http://"+addr+"/job/make"); string(got) != "made" {
		t.Fatalf("/job/make: %s", got)
	}
	none("an offload job after one that made each kind", read("/job/read"))
}
