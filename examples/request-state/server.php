<?php

// What PHP keeps for a request ends with it, as under PHP-FPM: PHP's
// session, a random seed. In isolated mode a thread serves one request at a
// time, so PHP's own sessions (session_start(), $_SESSION) work there.
//
//     cairo run server.php
//     curl -c jar 'localhost:8080/login?as=alice'
//     curl -b jar localhost:8080/me        # alice
//     curl localhost:8080/me               # nobody
//
// CAIRO_MODE=fibers serves it with a thread's requests side by side: there
// session_start() throws, and an output buffer is its fiber's.

declare(strict_types=1);

use Cairo\Config;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;

/** Sessions in the thread's memory, to show a save handler that server.php sets. */
final class MemorySessions implements SessionHandlerInterface, SessionIdInterface, SessionUpdateTimestampHandlerInterface
{
    /** @var array<string, string> */
    public array $data = [];
    public bool $inUse = false;

    public function open(string $path, string $name): bool
    {
        return true;
    }

    public function close(): bool
    {
        return true;
    }

    public function read(string $id): string|false
    {
        return $this->data[$id] ?? '';
    }

    public function write(string $id, string $data): bool
    {
        $this->data[$id] = $data;
        return true;
    }

    public function destroy(string $id): bool
    {
        unset($this->data[$id]);
        return true;
    }

    public function gc(int $max_lifetime): int|false
    {
        return 0;
    }

    public function create_sid(): string
    {
        return bin2hex(random_bytes(16));
    }

    public function validateId(string $id): bool
    {
        return isset($this->data[$id]);
    }

    public function updateTimestamp(string $id, string $data): bool
    {
        return $this->write($id, $data);
    }
}

/** What deferred callbacks saw, for /trace. */
final class Trace
{
    /** @var list<string> */
    public static array $lines = [];
}

$store = new MemorySessions();
// A save handler is the thread's, whether server.php sets it (SESSIONS=memory)
// or the first request that needs it does, as a file that is included once
// would (SESSIONS=lazy).
$handler = getenv('SESSIONS');
if ($handler === 'memory') {
    session_set_save_handler($store);
}
$begin = static function () use ($store, $handler): void {
    if ($handler === 'lazy' && !$store->inUse) {
        session_set_save_handler($store);
        $store->inUse = true;
    }
    session_start();
};

Config::concurrency(getenv('CAIRO_MODE') ?: 'isolated');
$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/login', function () use ($begin): void {
    $begin();
    $_SESSION['user'] = $_GET['as'] ?? 'guest';
    header('Content-Type: text/plain; charset=utf-8');
    echo 'logged in as ', $_SESSION['user'];
});

$http->get('/me', function () use ($begin): void {
    $begin();
    header('Content-Type: text/plain; charset=utf-8');
    echo $_SESSION['user'] ?? 'nobody';
});

// $_SESSION with no session_start(): empty, unless php.ini has
// session.auto_start, which starts the visitor's session with the request.
$http->get('/peek', function (): void {
    if (isset($_GET['as'], $_SESSION)) {
        $_SESSION['user'] = $_GET['as'];
    }
    header('Content-Type: text/plain; charset=utf-8');
    echo $_SESSION['user'] ?? 'nobody';
});

$http->get('/store', fn (): Response => Response::text(ini_get('session.save_handler') . ' ' . count($store->data)));

// ?seed= seeds mt_rand() for this request, which draws ?n= numbers: the
// next request draws from a seed of its own, not the rest of this sequence.
$http->get('/draw', function (Request $req): Response {
    if ($req->query('seed') !== null) {
        mt_srand((int) $req->query('seed'));
    }
    $draws = [];
    for ($n = max(1, min(10, (int) ($req->query('n') ?? 2))); $n > 0; $n--) {
        $draws[] = mt_rand();
    }
    return Response::json($draws);
});

// PHP's time limit would end the thread, in whatever request it serves by
// then. It is refused: a request's deadline is Middleware::timeout().
$http->get('/limit', fn (): Response => Response::json(set_time_limit(1)));

// Keeps its thread busy for ?ms= milliseconds.
$http->get('/spin', function (Request $req): Response {
    $until = hrtime(true) + 1_000_000 * max(0, min(5000, (int) $req->query('ms')));
    while (hrtime(true) < $until) {
    }
    return Response::text('spun');
});

// What a request defers runs after its answer, and is still the request's:
// in isolated mode the thread takes the next one only when it is done.
$http->get('/deferred', function (): void {
    $who = $_GET['who'] ?? '';
    Context::defer(static function () use ($who): void {
        Cairo\sleep(0.2);
        Trace::$lines[] = $who . ' sees ' . ($_GET['who'] ?? 'nobody');
    });
    header('Content-Type: text/plain; charset=utf-8');
    echo 'answered ', $who;
});

$http->get('/trace', fn (): Response => Response::json(Trace::$lines));

// Renders a page into an output buffer and waits in the middle, as a
// template that queries a database does.
$http->get('/buffered', function (Request $req): Response {
    $level = ob_get_level();
    ob_start();
    echo 'page of ', $req->query('name');
    Cairo\sleep(0.2);
    echo ', level ', ob_get_level() - $level;
    return Response::text((string) ob_get_clean());
});

// A fiber the handler makes itself writes into the handler's buffer.
$http->get('/nested', function (): Response {
    ob_start();
    $fiber = new Fiber(static function (): void {
        echo 'from ';
        Fiber::suspend();
        echo 'a fiber';
    });
    $fiber->start();
    Cairo\sleep(0.05);
    $fiber->resume();
    return Response::text((string) ob_get_clean());
});

// A fiber the handler makes itself starts a task and goes on writing: into
// the handler's buffer still, and a buffer it opens is the handler's too.
$http->get('/nested/task', function (): Response {
    ob_start();
    echo 'a';
    $inner = null;
    $fiber = new Fiber(static function () use (&$inner): void {
        echo 'b';
        $task = Cairo\async(static fn (): int => ob_get_level());
        echo 'c';
        ob_start();
        echo 'inner';
        Fiber::suspend();
        $inner = ob_get_clean();
        echo 'e', Cairo\await($task);
    });
    $fiber->start();
    echo 'd';
    $fiber->resume();
    return Response::json(['page' => ob_get_clean(), 'inner' => $inner]);
});

// A fiber of the handler's own leaves a buffer open after a task.
$http->get('/nested/left', function (): Response {
    $fiber = new Fiber(static function (): void {
        Cairo\async(static fn (): int => 1);
        ob_start();
        echo 'left by a fiber';
        Fiber::suspend();
    });
    $fiber->start();
    return Response::text('ok');
});

// What a request and a task of it find open.
$http->get('/levels', function (): Response {
    $level = ob_get_level();
    $task = Cairo\async(static fn (): array => [ob_get_level(), ob_get_level() > 0 ? ob_get_contents() : null]);
    return Response::json(['handler' => $level, 'task' => Cairo\await($task)]);
});

// Leaves its buffer open: it ends with the request.
$http->get('/unclosed', function (): Response {
    ob_start();
    echo 'left open';
    return Response::text('ok');
});

$http->serve();
