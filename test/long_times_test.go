package test

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// longTimesApp declares and uses a time that no clock counts to, which is
// how code says "never": the timeout of a server's requests, the time an
// answer is kept, a server's write timeout and the timeout of a call that a
// gRPC client makes. Its own gRPC server has no limit on a call's time, so a
// call has the deadline that its client gave it and no other.
const longTimesApp = `<?php

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Grpc\Client;
use Cairo\Http\{Request, Response, Stream};
use Cairo\Middleware;

use function Cairo\sleep;

final class Deadlines
{
    /**
     * @param array<string, mixed> $request
     * @return array<string, mixed>
     */
    public function SayHello(array $request, Context $ctx): array
    {
        if ($request['name'] === 'rust') {
            return ['message' => json_encode(\Native\Rprobe\context(), JSON_THROW_ON_ERROR)];
        }
        return ['message' => $ctx->deadline() === null ? 'no deadline' : 'a deadline'];
    }
}

$long = getenv('LONG') === 'max' ? (float) PHP_INT_MAX : (float) getenv('LONG');
$app = new App();

$http = $app->http((string) getenv('CAIRO_HTTP'))->timeouts(write: $long);
$built = 0;
$http->get('/kept', function () use (&$built): Response {
    return Response::text((string) ++$built);
})->cache(ttl: $long, staleWhileRevalidate: $long);
$http->get('/stream', fn (): Response => Response::stream(function (Stream $out): void {
    $out->write('one ');
    sleep(0.05);
    $out->write('two');
}));
$http->get('/grpc', function (Request $req) use ($long): Response {
    $client = new Client((string) $req->query('target'), ['protos' => [(string) getenv('PROTO')]]);
    $reply = $client->call('/helloworld.Greeter/SayHello', ['name' => 'Cairo'], ['timeout' => $long]);
    return Response::text((string) $reply['message']);
});

$timed = $app->http((string) getenv('CAIRO_TIMED'))->use(Middleware::timeout($long));
$timed->get('/', fn (): Response => Response::text('in time'));

$app->grpc((string) getenv('CAIRO_GRPC'))
    ->proto((string) getenv('PROTO'))
    ->service('helloworld.Greeter', Deadlines::class);

return $app;
`

// startLongTimes serves longTimesApp with the time that long names, and
// returns the addresses of its two HTTP servers and of its gRPC server.
func startLongTimes(t *testing.T, long string) (addr, timed, calls string) {
	t.Helper()
	proto, err := filepath.Abs("../examples/greeter/proto/helloworld.proto")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "server.php"), []byte(longTimesApp), 0o644); err != nil {
		t.Fatal(err)
	}
	addr, timed, calls = freeAddr(), freeAddr(), freeAddr()
	env := []string{"LONG=" + long, "CAIRO_TIMED=" + timed, "CAIRO_GRPC=" + calls, "PROTO=" + proto}
	startIn(t, dir, addr, env, "server.php", "--threads", "1")
	for _, other := range []string{timed, calls} {
		if err := waitFor(other, 10*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	return addr, timed, calls
}

// farCall makes a call that its client gives 292 years, the longest time
// that a number of nanoseconds holds, and returns the reply's message. Such
// a deadline is past the year 2262, where nanoseconds since 1970 stop
// counting.
func farCall(t *testing.T, calls, name string) string {
	t.Helper()
	conn, err := grpc.NewClient(calls, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), math.MaxInt64)
	defer cancel()
	reply, err := (&greeter{conn: conn, svc: greeterService(t)}).call(ctx, "SayHello", map[string]any{"name": name})
	if err != nil {
		t.Fatal(err)
	}
	return reply.Get(reply.Descriptor().Fields().ByName("message")).String()
}

// A time that no clock counts to is thirty years to the server, whatever
// its CPU: a request under such a timeout is served, the answer is kept, the
// stream is written and the call is made, with a deadline that PHP can
// count to. The other way, PHP is told of no deadline for a call whose own
// is past what nanoseconds tell, and the call is served.
func TestTimesThatNoClockCountsTo(t *testing.T) {
	for _, long := range []string{"1e10", "max"} {
		t.Run(long, func(t *testing.T) {
			addr, timed, calls := startLongTimes(t, long)
			for _, c := range []struct{ what, url, want string }{
				{"a request under the timeout", "http://" + timed + "/", "in time"},
				{"an answer that is kept", "http://" + addr + "/kept", "1"},
				{"the kept answer, asked for again", "http://" + addr + "/kept", "1"},
				{"a stream under the write timeout", "http://" + addr + "/stream", "one two"},
				{"a gRPC call with the timeout", "http://" + addr + "/grpc?target=" + calls, "a deadline"},
			} {
				if status, got := body(t, c.url); status != 200 || string(got) != c.want {
					t.Errorf("%s: %d %q, want %q", c.what, status, got, c.want)
				}
			}
			if got := farCall(t, calls, "x"); got != "no deadline" {
				t.Errorf("a call that its client gives 292 years: %q, want no deadline", got)
			}
		})
	}
}

// A Rust function that waits is told of its call's deadline in nanoseconds
// since 1970 as well: under a call whose deadline they do not tell it has
// none, and all the time it asks for.
func TestARustFunctionUnderADeadlineNanosecondsDoNotTell(t *testing.T) {
	needsRust(t)
	_, _, calls := startLongTimes(t, "max")
	raw := farCall(t, calls, "rust")
	var seen struct {
		Deadline  bool
		Remaining *int `json:"remaining_ms"`
		Done      bool
	}
	if err := json.Unmarshal([]byte(raw), &seen); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	if seen.Deadline || seen.Remaining != nil || seen.Done {
		t.Errorf("under a call that its client gives 292 years: %s, want no deadline", raw)
	}
}
