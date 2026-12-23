<?php

// Thread supervision: a PHP thread that dies (here, a fatal error from
// memory_limit) is restarted, and the requests it held get 500 instead of
// hanging. An offload thread that dies is restarted too, and the fiber that
// waits for the job it ran gets an OffloadException. App::maxRequests() and App::maxMemory() replace a thread with a
// fresh one before leaks pile up, without failing any request, and the old
// one serves until the new one has run this file (CAIRO_BOOT_MS makes that
// take time, as booting a framework does).
// App::maxInFlight() caps requests per thread; the rest wait in Go.

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Context\Canceled;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\async;
use function Cairo\await;
use function Cairo\offload;
use function Cairo\sleep;

/** Changes every time a PHP thread runs server.php, so a test can see restarts. */
final class Boot
{
    public static string $id = '';
    /** @var list<string> grows on every /grow, to stand in for a leak */
    public static array $leak = [];
    /** How many requests wait in /slow on this thread. */
    public static int $waiting = 0;
    /** How many objects of /leftover waited in their destructor and went on. */
    public static int $freed = 0;
}

/** What /leftover leaves in a cycle, for PHP's collector to free. */
final class Leftover
{
    private self $cycle;

    public function __construct(private readonly bool $throws)
    {
        $this->cycle = $this;
    }

    public function __destruct()
    {
        if ($this->throws) {
            throw new RuntimeException('thrown by a destructor');
        }
        // As a statement does that tells its server it is gone: a wait for
        // an answer, here one that takes 10 ms and does not come.
        [$here, $there] = stream_socket_pair(STREAM_PF_UNIX, STREAM_SOCK_STREAM, 0);
        stream_set_timeout($here, 0, 10_000);
        fread($here, 1);
        Boot::$freed++;
    }
}
Boot::$id = bin2hex(random_bytes(6));
usleep((int) getenv('CAIRO_BOOT_MS') * 1000);
// A line for each run of this file, so a test can count them: an offload
// thread runs it at its first job unless the server was told how many to start.
if (($log = getenv('CAIRO_BOOT_LOG')) !== false) {
    file_put_contents($log, Boot::$id . "\n", FILE_APPEND | LOCK_EX);
}

/** For offload(): which run of server.php the offload thread is. */
function boot_id(): string
{
    return Boot::$id;
}

/** A fatal error: PHP ends the whole thread that runs it. */
function exhaust_memory(): never
{
    ini_set('memory_limit', '16M');
    $hog = [];
    while (true) {
        $hog[] = str_repeat('x', 1 << 20);
    }
}

$app = new App();
if (in_array(getenv('CAIRO_CONCURRENCY'), ['isolated', 'classic'], true)) {
    $app->concurrency(getenv('CAIRO_CONCURRENCY'));
}
$app->maxRequests((int) (getenv('CAIRO_MAX_REQUESTS') ?: 0))
    ->maxMemory(getenv('CAIRO_MAX_MEMORY') ?: 0)
    ->maxInFlight(requests: (int) (getenv('CAIRO_MAX_IN_FLIGHT') ?: 0))
    ->maxRunning(threads: (int) (getenv('CAIRO_MAX_RUNNING') ?: 0));

$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/boot', fn (): Response => Response::text(Boot::$id));

// Waits on Go, so it is in flight when another request kills the thread.
$http->get('/slow', function (): Response {
    Boot::$waiting++;
    sleep(1);
    return Response::text(Boot::$id);
});

// Held for as long as its client stays, which hears at once which thread
// has it: a thread that was replaced meanwhile lives on with it.
$http->get('/held', function (Request $req): Response {
    $req->earlyHints(['X-Boot' => Boot::$id]);
    sleep(60);
    return Response::text(Boot::$id);
});

$http->get('/waiting', fn (): Response => Response::text((string) Boot::$waiting));

// How many memory mappings the process has: a fiber's stack is one, and its
// guard page another. 0 where the system does not say.
$http->get('/mappings', function (): Response {
    $maps = @file('/proc/self/maps');
    return Response::text((string) ($maps === false ? 0 : count($maps)));
});

// The same, from an async() task.
$http->get('/slow-async', function (): Response {
    return Response::text(await(async(function (): string {
        sleep(1);
        return Boot::$id;
    })));
});

// A fatal error: PHP ends the whole thread, not only this request.
$http->get('/crash', fn (): Response => exhaust_memory());

// One allocation past PHP's hard memory limit (twice memory_limit), where
// PHP 8.6 ends its process: here it is the same fatal error of the thread.
$http->get('/hard', function (): Response {
    ini_set('memory_limit', '16M');
    return Response::text((string) strlen(sprintf('%0100000000d', 1)));
});

// exit() ends the whole thread too. The task is waiting when it does: PHP
// unwinds it, its cleanup throws, and it catches that, as a framework's
// error handler would.
$http->get('/exit', function (): never {
    async(function (): void {
        try {
            try {
                sleep(5);
            } finally {
                throw new RuntimeException('cleanup failed');
            }
        } catch (Throwable) {
        }
    });
    exit(1);
});

// The same two ends after the answer, in the work a request leaves for
// afterwards: the client has its 200, and the thread still ends.
$http->get('/crash/after', function (): Response {
    Context::defer(static fn () => exhaust_memory());
    return Response::text(Boot::$id);
});
$http->get('/exit/after', function (): Response {
    Context::defer(static function (): never {
        exit(0);
    });
    return Response::text(Boot::$id);
});

// A request that leaves an object in a cycle, and a task of which failed:
// Cairo has PHP collect such cycles when the request is over, after its
// context has ended. What is freed then waits (?leaves=waits: a destructor;
// ?leaves=statement: a statement that PostgreSQL has prepared, which tells
// the server that it is gone) or throws (?leaves=throws): neither ends the
// thread, and the wait is one that cleanup may make.
$http->get('/leftover', function (Request $req): Response {
    if ($req->query('leaves') === 'statement') {
        $pdo = new PDO((string) getenv('CAIRO_TEST_PGSQL'), (string) getenv('CAIRO_TEST_PGSQL_USER'), (string) getenv('CAIRO_TEST_PGSQL_PASSWORD'), [
            PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION,
            PDO::PGSQL_ATTR_DISABLE_PREPARES => false,
        ]);
        $held = new ArrayObject();
        $held['cycle'] = $held;
        $held['statement'] = $pdo->prepare('SELECT 1');
        $held['statement']->execute();
    } else {
        new Leftover($req->query('leaves') === 'throws');
    }
    try {
        await(async(static fn () => throw new RuntimeException('a task that fails')));
    } catch (RuntimeException) {
    }
    return Response::text(Boot::$id);
});
$http->get('/freed', fn (): Response => Response::text((string) Boot::$freed));

// Its client leaves, and it still has work to do: PHP for a while, then a
// question to Go, which answers that the request is over. A server that is
// told to stop meanwhile lets it finish.
$http->get('/left', function (): Response {
    try {
        sleep(30);
        return Response::text(Boot::$id);
    } finally {
        $until = hrtime(true) + 500_000_000;
        while (hrtime(true) < $until) {
        }
        try {
            gethostbyname('localhost');
        } catch (Canceled) {
        }
        error_log('left: cleaned up');
    }
});

$http->get('/offload/boot', fn (): Response => Response::text(offload('boot_id')));

// The same fatal error in an offloaded job: the offload thread ends, and
// this request, on its own thread, is told.
$http->get('/offload/crash', function (): Response {
    try {
        return Response::text((string) offload('exhaust_memory'));
    } catch (Cairo\OffloadException $e) {
        return Response::text($e::class . ': ' . $e->getMessage());
    }
});

$http->get('/grow', function (): Response {
    Boot::$leak[] = str_repeat('x', 4 << 20);
    return Response::text(Boot::$id);
});

return $app;
