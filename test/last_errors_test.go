package test

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The app of the test: a request that makes an error and then waits in one
// of five ways, one that makes errors of its own, and one that reads them.
const lastErrorsApp = `<?php
use Cairo\Http\Request;
use Cairo\Http\Response;
use function Cairo\sleep;

$app = (new Cairo\App())->timeSlice(0.005);
$http = $app->http(getenv('CAIRO_HTTP'));

$http->get('/mine/{how}', function (Request $req): Response {
    @trigger_error('mine', E_USER_WARNING);
    switch ($req->param('how')) {
        case 'sleep':
            sleep(0.3);
            break;
        case 'await':
            Cairo\await(Cairo\async(static fn () => sleep(0.3)));
            break;
        case 'database':
            $pdo = new PDO((string) getenv('CAIRO_TEST_MYSQL'), (string) getenv('CAIRO_TEST_MYSQL_USER'), (string) getenv('CAIRO_TEST_MYSQL_PASSWORD'));
            $pdo->query('SELECT SLEEP(0.3)')->fetchAll();
            break;
        case 'go':
            $conn = Cairo\Net\dial('tcp', (string) getenv('SLOW_ADDR'));
            $conn->write("hello\n");
            $conn->readLine();
            $conn->close();
            break;
        case 'slice':
            for ($end = hrtime(true) + 300_000_000; hrtime(true) < $end;) {
            }
            break;
    }
    return Response::text(error_get_last()['message'] ?? 'none');
});

$http->get('/other', function (): Response {
    @trigger_error('other', E_USER_WARNING);
    json_decode('{');
    return Response::text('ok');
});

$http->get('/read', fn (): Response => Response::text((error_get_last()['message'] ?? 'none') . ' ' . json_last_error()));

return $app;
`

// slowServer answers each line after 300 ms: a wait on Go's side.
func slowServer(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				if _, err := bufio.NewReader(c).ReadString('\n'); err == nil {
					time.Sleep(300 * time.Millisecond)
					c.Write([]byte("done\n"))
				}
			}(c)
		}
	}()
	return ln.Addr().String()
}

// The last error of a call (error_get_last(), json_last_error()) is its
// request's: a request starts with none, reads none of another's while that
// one waits, and finds its own after a wait of any kind, a time slice that
// made it give way included, whatever another request did meanwhile. One
// PHP thread, so the requests share it.
func TestLastErrorIsTheRequestsOwn(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "server.php"), []byte(lastErrorsApp), 0o644); err != nil {
		t.Fatal(err)
	}
	addr := freeAddr()
	startIn(t, dir, addr, []string{"SLOW_ADDR=" + slowServer(t)}, "server.php", "--threads", "1")
	base := "http://" + addr
	read := func(path string) string {
		_, got := body(t, base+path)
		return strings.TrimSpace(string(got))
	}

	if got := read("/other"); got != "ok" {
		t.Fatalf("/other: %s", got)
	}
	if got := read("/read"); got != "none 0" {
		t.Errorf("a request after another that made errors: %q, want none", got)
	}

	hows := []string{"sleep", "await", "go", "slice"}
	if os.Getenv("CAIRO_TEST_MYSQL") != "" {
		hows = append(hows, "database")
	}
	for _, how := range hows {
		var wg sync.WaitGroup
		var mine string
		wg.Add(1)
		go func() {
			defer wg.Done()
			mine = read("/mine/" + how)
		}()
		time.Sleep(100 * time.Millisecond)
		// While it waits: another request reads none of its error and makes its own.
		if got := read("/read"); got != "none 0" {
			t.Errorf("%s: a request while another waits: %q, want none", how, got)
		}
		if got := read("/other"); got != "ok" {
			t.Errorf("%s: /other: %s", how, got)
		}
		wg.Wait()
		if mine != "mine" {
			t.Errorf("%s: the request read %q after its wait, want its own error", how, mine)
		}
	}
}
