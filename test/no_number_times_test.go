package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// noNumberTimes gives each wait that takes a time from the app a time that
// is not more than none: NAN, a negative one and zero. Each runs under a
// context of two seconds, so a wait that took its time for no limit ends as
// that context does, which is another line than the one it must give. A
// warning of PHP's from Cairo's own files is a line too.
const noNumberTimes = `<?php

declare(strict_types=1);

use Cairo\Channel;
use Cairo\Context;

use function Cairo\select;
use function Cairo\sleep;

/** What $fn returned or threw, under a context that ends two seconds from now. */
function cairo_test_under(callable $fn): string
{
    try {
        return (string) json_encode(Context::current()->withTimeout(2.0)->run($fn));
    } catch (Throwable $e) {
        return $e::class;
    }
}

/** What $ctx has left, and what becomes of a sleep under it. */
function cairo_test_past(Context $ctx): string
{
    return var_export($ctx->remaining(), true) . ' left, a sleep under it: '
        . cairo_test_under(static fn () => $ctx->run(static fn () => sleep(0.05)));
}

function cairo_test_times(): string
{
    $said = '';
    set_error_handler(static function (int $level, string $message) use (&$said): bool {
        $said .= "PHP says: $message\n";
        return true;
    });
    $nan = fdiv(0.0, 0.0);   // made at run time: not a constant that a compiler folds
    foreach (['NAN' => NAN, 'a NAN that was computed' => $nan, '-1' => -1.0, '0' => 0.0] as $name => $time) {
        $said .= "sleep($name): " . cairo_test_under(static fn () => sleep($time)) . "\n";
        $said .= "select($name): " . cairo_test_under(static fn () => select([new Channel()], $time)) . "\n";
        $said .= "withTimeout($name): " . cairo_test_past(Context::current()->withTimeout($time)) . "\n";
    }
    $said .= 'withDeadline(NAN): ' . cairo_test_past(Context::current()->withDeadline(NAN)) . "\n";
    $said .= 'withDeadline(-1): ' . cairo_test_past(Context::current()->withDeadline(-1.0)) . "\n";
    foreach (['acquireTimeout' => [$nan, 0.0, 0.0], 'maxLifetime' => [null, $nan, 0.0], 'maxIdleTime' => [null, 0.0, $nan]] as $name => $times) {
        try {
            new Cairo\Pool(static fn (): stdClass => new stdClass(), 2, ...$times);
            $said .= "new Pool($name: NAN): made\n";
        } catch (Throwable $e) {
            $said .= "new Pool($name: NAN): " . $e::class . "\n";
        }
    }
    restore_error_handler();
    return $said;
}
`

const noNumberScript = `<?php
require __DIR__ . '/times.php';
echo cairo_test_times();
`

const noNumberApp = `<?php
require __DIR__ . '/times.php';

$app = new Cairo\App();
$app->http((string) getenv('CAIRO_HTTP'))
    ->get('/times', static fn (): Cairo\Http\Response => Cairo\Http\Response::text(cairo_test_times()));
return $app;
`

// A time that is not more than none is none, on every PHP: a sleep returns,
// a select() that finds no case ready gives up, a context is past its
// deadline as it is made, and a pool refuses it as it refuses a negative
// time. NAN is such a time, and two things of PHP's stood
// in the way: max(0.0, NAN), which cut a time off at none, is 0.0 on PHP 8.3
// and NAN from PHP 8.4 on, and opcache turns a negated comparison round
// (!($a > $b) into $a <= $b), which is another answer for NAN. opcache is on
// in a server and off for a script of `cairo php`, so both are asked, and the
// server often enough for the JIT to compile the code where PHP has one.
func TestATimeThatIsNoNumberIsNone(t *testing.T) {
	dir := t.TempDir()
	// opcache leaves a file out of its cache that changed in the last two
	// seconds (opcache.file_update_protection), and what it leaves out is
	// neither optimized nor compiled: these files are older.
	old := time.Now().Add(-time.Hour)
	for name, content := range map[string]string{"times.php": noNumberTimes, "script.php": noNumberScript, "server.php": noNumberApp} {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, old, old); err != nil {
			t.Fatal(err)
		}
	}
	const isPast = "0.0 left, a sleep under it: Cairo\\Context\\DeadlineExceeded\n"
	var lines strings.Builder
	for _, name := range []string{"NAN", "a NAN that was computed", "-1", "0"} {
		lines.WriteString("sleep(" + name + "): null\n")
		lines.WriteString("select(" + name + "): [null,null,false]\n")
		lines.WriteString("withTimeout(" + name + "): " + isPast)
	}
	lines.WriteString("withDeadline(NAN): " + isPast + "withDeadline(-1): " + isPast)
	for _, name := range []string{"acquireTimeout", "maxLifetime", "maxIdleTime"} {
		lines.WriteString("new Pool(" + name + ": NAN): InvalidArgumentException\n")
	}
	want := lines.String()

	t.Run("a script", func(t *testing.T) {
		got := runCLI(t, cliRun{args: []string{"php", filepath.Join(dir, "script.php")}})
		if got.status != 0 || got.stderr != "" || got.stdout != want {
			t.Errorf("status %d, stderr %q\ngot:\n%swant:\n%s", got.status, got.stderr, got.stdout, want)
		}
	})
	t.Run("a request", func(t *testing.T) {
		addr := freeAddr()
		startIn(t, dir, addr, nil, "server.php", "--threads", "1")
		for i := range 300 {
			if status, got := body(t, "http://"+addr+"/times"); status != 200 || string(got) != want {
				t.Fatalf("request %d: status %d\ngot:\n%swant:\n%s", i+1, status, got, want)
			}
		}
	})
}
