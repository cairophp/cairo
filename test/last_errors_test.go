package test

import (
	"bufio"
	"encoding/json"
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

// In the tests' binary: what Cairo's own PHP left on the main context, and
// what the thread keeps for the requests in flight (test/probe/main_errors.go).
$http->get('/main-errors', fn (): Response => Response::text(json_encode(Cairo\Native::call('probe.main_errors'))));
$http->get('/entries', fn (): Response => Response::text(json_encode(Cairo\Native::call('probe.request_entries'))));

// A task that outlives its request (under withoutCancel()), makes an error
// after the request ended, and waits with it while other requests run.
$http->get('/outlive', function (Request $req, Cairo\Context $ctx): Response {
    Cairo\async(static fn () => $ctx->withoutCancel(5)->run(static function (): void {
        sleep(0.05);
        @trigger_error('task', E_USER_WARNING);
        json_decode('{');
        sleep(0.1);
    }));
    return Response::text('ok');
});

// An error whose state finds no memory at the switch to the next request:
// the second take from here, after the one of the tests' check of the main
// context (test/probe/main_errors.go) as this request waits.
$http->get('/no-memory', function (): Response {
    @trigger_error('mine', E_USER_WARNING);
    Cairo\Native::call('probe.no_memory_at_take', ['n' => 2]);
    $caught = [];
    for ($i = 0; $i < 12; $i++) {
        set_error_handler(function (int $level, string $message) use (&$caught): bool {
            $caught[] = $message;
            return true;
        });
    }
    sleep(0.3);
    return Response::text(implode(' ', [error_get_last()['message'] ?? 'none', ...$caught]));
});
$http->get('/warn', function (): Response {
    @trigger_error('theirs', E_USER_WARNING);
    return Response::text(error_get_last()['message'] ?? 'none');
});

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
	read := lastErrorsServer(t)
	if got := read("/other"); got != "ok" {
		t.Fatalf("/other: %s", got)
	}
	if got := read("/read"); got != "none 0" {
		t.Errorf("a request after another that made errors: %q, want none", got)
	}
	waitEachWay(t, read)
}

// Cairo's own PHP that runs on PHP's main context between the fibers of the
// requests (the scheduler) runs with the state of the request that ran last,
// which nothing moves: a last error it left there would be that request's.
// It must leave none, through waits of each kind. The tests' binary checks
// each time the main context gives way to a request's fiber.
func TestCairosOwnPHPLeavesNoLastError(t *testing.T) {
	needsNative(t)
	read := lastErrorsServer(t)
	waitEachWay(t, read)
	var got struct{ Seen, Left int64 }
	if err := json.Unmarshal([]byte(read("/main-errors")), &got); err != nil {
		t.Fatal(err)
	}
	if got.Seen == 0 {
		t.Fatal("the main context was never checked")
	}
	if got.Left != 0 {
		t.Errorf("Cairo's own PHP left a last error on the main context %d of %d times", got.Left, got.Seen)
	}
}

// Tasks that outlive their requests and make errors after them leave
// nothing that the thread keeps: what it holds for the requests in flight
// does not grow with the number of such tasks.
func TestATaskThatOutlivesItsRequestLeavesNothing(t *testing.T) {
	needsNative(t)
	read := lastErrorsServer(t)
	kept := func(n int) (got struct{ Entries, Held int }) {
		for i := 0; i < n; i++ {
			if r := read("/outlive"); r != "ok" {
				t.Fatalf("/outlive: %s", r)
			}
		}
		time.Sleep(500 * time.Millisecond) // every task has ended
		if err := json.Unmarshal([]byte(read("/entries")), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	few, many := kept(20), kept(200)
	if many.Entries > few.Entries || many.Held != 0 {
		t.Errorf("kept for the requests after 20 tasks that outlived them: %+v, after 200 more: %+v", few, many)
	}
}

// A state that finds no memory when its request waits is cleared: the
// request beside it reads none of it, and the request that made it loses it.
func TestALastErrorThatCannotBeKeptIsNobodys(t *testing.T) {
	needsNative(t)
	read := lastErrorsServer(t)
	var mine string
	done := make(chan struct{})
	go func() {
		defer close(done)
		mine = read("/no-memory")
	}()
	time.Sleep(100 * time.Millisecond)
	if got := read("/read"); got != "none 0" {
		t.Errorf("a request while another's state found no memory: %q, want none", got)
	}
	if got := read("/warn"); got != "theirs" {
		t.Errorf("an error beside a request whose handlers found no memory: %q, want it to be its request's", got)
	}
	<-done
	if mine != "none" {
		t.Errorf("the request whose state found no memory read %q after its wait, want none", mine)
	}
}

// lastErrorsServer serves lastErrorsApp on one PHP thread, so the requests
// share it, and returns what a GET of a path answers.
func lastErrorsServer(t *testing.T) func(path string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "server.php"), []byte(lastErrorsApp), 0o644); err != nil {
		t.Fatal(err)
	}
	addr := freeAddr()
	startIn(t, dir, addr, []string{"SLOW_ADDR=" + slowServer(t)}, "server.php", "--threads", "1")
	base := "http://" + addr
	return func(path string) string {
		_, got := body(t, base+path)
		return strings.TrimSpace(string(got))
	}
}

// waitEachWay has a request make an error and wait in each way while another
// request reads and makes its own: each finds only its own.
func waitEachWay(t *testing.T, read func(path string) string) {
	t.Helper()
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

// The app of the offload test: a job that makes errors of each kind, and
// one that reads them, on the one offload thread.
const offloadErrorsApp = `<?php
use Cairo\Http\Response;
use function Cairo\offload;

function make_errors(): string
{
    @trigger_error('job of the first request', E_USER_WARNING);
    json_decode('{');
    @preg_match('/(?:\D+|<\d+>)*[!?]/', str_repeat('foobar foobar foobar', 1000));
    libxml_use_internal_errors(true);
    simplexml_load_string('<first');
    if (function_exists('openssl_pkey_get_private')) {
        @openssl_pkey_get_private('no key');
    }
    return 'made';
}

// libxml2's own last error, which libxml_get_last_error() reads where the
// app has not asked for internal errors (and always on PHP 8.3).
function make_xml_error(): string
{
    libxml_use_internal_errors(false);
    @simplexml_load_string('<first');
    return 'made';
}

function read_errors(): array
{
    $xml = libxml_get_last_error();
    return [
        'error_get_last' => error_get_last()['message'] ?? null,
        'json' => json_last_error(),
        'preg' => preg_last_error(),
        'libxml' => $xml ? trim($xml->message) : null,
        'openssl' => function_exists('openssl_error_string') ? (openssl_error_string() ?: null) : null,
    ];
}

@trigger_error('server.php', E_USER_WARNING);
$app = (new Cairo\App())->offloadThreads(1);
if (getenv('MODE') === 'isolated') {
    $app->concurrency('isolated');
}
$http = $app->http(getenv('CAIRO_HTTP'));
$http->get('/make', fn (): Response => Response::text(offload('make_errors')));
$http->get('/read', fn (): Response => Response::text(json_encode(offload('read_errors'))));
$http->get('/make-xml', fn (): Response => Response::text(offload('make_xml_error')));
return $app;
`

// An offload thread runs the jobs of every request: each job begins with
// no last error of any kind, neither one that server.php left on the thread
// nor one that the job before it made, in fiber and in isolated mode.
func TestAnOffloadJobReadsNoOtherJobsLastError(t *testing.T) {
	none := `{"error_get_last":null,"json":0,"preg":0,"libxml":null,"openssl":null}`
	for _, mode := range []string{"fiber", "isolated"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "server.php"), []byte(offloadErrorsApp), 0o644); err != nil {
			t.Fatal(err)
		}
		addr := freeAddr()
		startIn(t, dir, addr, []string{"MODE=" + mode}, "server.php", "--threads", "1")
		read := func(path string) string {
			_, got := body(t, "http://"+addr+path)
			return strings.TrimSpace(string(got))
		}
		if got := read("/read"); got != none {
			t.Errorf("%s: the first job: %s, want %s", mode, got, none)
		}
		if got := read("/make"); got != "made" {
			t.Fatalf("%s: /make: %s", mode, got)
		}
		if got := read("/read"); got != none {
			t.Errorf("%s: a job after another that made errors: %s, want %s", mode, got, none)
		}
		if got := read("/make-xml"); got != "made" {
			t.Fatalf("%s: /make-xml: %s", mode, got)
		}
		if got := read("/read"); got != none {
			t.Errorf("%s: a job after one that left libxml2's own last error: %s, want %s", mode, got, none)
		}
	}
}

// The app of the job-state test: a job that changes what a request begins
// with (the default locale, a registered static, an open output buffer, a
// random seed), and one that reads it, on one offload thread.
const offloadStateApp = `<?php
use Cairo\Http\Response;
use function Cairo\offload;

final class Tenant
{
    public static string $name = 'declared';
    public static array $seen = [];
}
Cairo\RequestLocal::register(Tenant::class, 'name', 'seen');
Tenant::$name = 'server.php';

function change_state(): string
{
    if (class_exists(Locale::class)) {
        Locale::setDefault('de_DE');
    }
    Tenant::$name = 'first job';
    Tenant::$seen[] = 'first job';
    ob_start();
    echo 'output of the first job';
    mt_srand(42);
    mt_rand();
    return 'changed';
}

function read_state(): array
{
    return [
        'locale' => class_exists(Locale::class) ? Locale::getDefault() : 'none',
        'name' => Tenant::$name,
        'seen' => count(Tenant::$seen),
        'buffers' => ob_get_level(),
        'rand' => mt_rand(),
    ];
}

function seeded_second(): int
{
    mt_srand(42);
    mt_rand();
    return mt_rand();
}

$app = new Cairo\App();
if (getenv('LATE') !== '1') {
    $app->offloadThreads(1);
}
if (getenv('MODE') === 'isolated') {
    $app->concurrency('isolated');
}
$http = $app->http(getenv('CAIRO_HTTP'));
$http->get('/change', fn (): Response => Response::text(offload('change_state')));
$http->get('/read', fn (): Response => Response::text(json_encode(offload('read_state'))));
$http->get('/seeded', fn (): Response => Response::text((string) offload('seeded_second')));
return $app;
`

// An offload job begins with what a request begins with: the default
// locale and the values of the registered statics that the thread had once
// server.php ran (also where the thread took its first job before it ran
// server.php), the output buffers it had then, and no seed of mt_srand():
// nothing of the job before it, in fiber and in isolated mode.
func TestAnOffloadJobBeginsAsARequestDoes(t *testing.T) {
	cases := []struct {
		mode, late string
		args       []string
	}{{"fiber", "0", nil}, {"isolated", "0", nil}, {"fiber", "1", nil}, {"fiber", "0", []string{"--php-ini", hardenedINI(t, "")}}}
	for _, c := range cases {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "server.php"), []byte(offloadStateApp), 0o644); err != nil {
			t.Fatal(err)
		}
		addr := freeAddr()
		startIn(t, dir, addr, []string{"MODE=" + c.mode, "LATE=" + c.late}, append([]string{"server.php", "--threads", "1"}, c.args...)...)
		read := func(path string) string {
			_, got := body(t, "http://"+addr+path)
			return strings.TrimSpace(string(got))
		}
		state := func() map[string]any {
			var s map[string]any
			if err := json.Unmarshal([]byte(read("/read")), &s); err != nil {
				t.Fatalf("%s: %v", c.mode, err)
			}
			return s
		}
		first := state()
		if got := read("/change"); got != "changed" {
			t.Fatalf("%s: /change: %s", c.mode, got)
		}
		after := state()
		for _, key := range []string{"locale", "name", "seen", "buffers"} {
			if after[key] != first[key] {
				t.Errorf("%s (late %s): %s after another job: %v, want %v as the first job had", c.mode, c.late, key, after[key], first[key])
			}
		}
		if first["name"] != "server.php" || first["buffers"] != float64(0) {
			t.Errorf("%s (late %s): the first job: %v", c.mode, c.late, first)
		}
		if c.late == "0" {
			read("/change")
			if got := state()["rand"]; got == mustFloat(t, read("/seeded")) {
				t.Errorf("%s: a job after mt_srand(42) in another drew the seed's next number", c.mode)
			}
		}
	}
}

func mustFloat(t *testing.T, s string) float64 {
	t.Helper()
	var f float64
	if err := json.Unmarshal([]byte(s), &f); err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return f
}
