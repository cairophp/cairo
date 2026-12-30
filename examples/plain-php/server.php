<?php

// PHP's own way to read a request and to answer it, in any route and in
// every mode: $_GET, $_POST, $_COOKIE, $_SERVER, $_FILES, php://input,
// filter_input(), session_start(), echo, header(), setcookie(),
// http_response_code(), flush() and exit(). In fiber mode many requests run
// at once on one PHP thread, and each has its own of all of these, also after
// a wait.
//
//   cairo run examples/plain-php/server.php
//   curl -i 'localhost:8080/hello?name=Mona'

declare(strict_types=1);

use Cairo\Config;
use Cairo\Http\Response;
use Cairo\Http\Server;
use Cairo\Middleware;

use function Cairo\async;
use function Cairo\await;

if ($mode = getenv('CAIRO_CONCURRENCY')) {
    Config::concurrency($mode);
}

$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');
$http->use(Middleware::timeout(3.0));

/** What a page's code calls from anywhere: it needs no request and no response object. */
function greeting(): string
{
    return 'Hello, ' . htmlspecialchars((string) ($_GET['name'] ?? 'world')) . '!';
}

$http->get('/hello', function (): void {
    setcookie('seen', '1');
    header('X-Page: hello');
    echo '<h1>', greeting(), '</h1>';
});

// The visitor's own session. Another request of the same visitor waits in
// session_start() until this one has written it, and holds no thread.
$http->get('/visits', function (): void {
    session_start();
    $_SESSION['visits'] = ($_SESSION['visits'] ?? 0) + 1;
    echo 'Visit ', $_SESSION['visits'];
});

// The usual "redirect and stop".
$http->get('/old', function (): void {
    header('Location: /hello');
    exit;
});

$http->get('/missing', function (): void {
    http_response_code(404);
    exit("No such page\n");
});

// What the code sets beside an answer that it returns goes out with it.
$http->get('/returned', function (): Response {
    setcookie('seen', '1');
    header('X-Page: returned');
    header('Content-Type: text/html');   // the Response names its own, which counts
    return new Response(200, ['Content-Type' => 'application/json', 'Set-Cookie' => 'mine=1'], '{"answer":42}');
});
$http->get('/data', function (): array {
    http_response_code(404);
    header('Content-Type: application/problem+json');
    return ['error' => 'no such thing'];
});

$http->post('/form', function (): array {
    return [
        'raw' => file_get_contents('php://input'),
        'post' => $_POST,
        'request' => $_REQUEST,
        'age' => filter_input(INPUT_POST, 'age', FILTER_VALIDATE_INT),
        'files' => array_map(static fn (array $f): string => $f['name'] . ' ' . file_get_contents($f['tmp_name']), $_FILES),
    ];
});

// flush() sends what is there: the client reads the first line half a second
// before the second one.
$http->get('/progress', function (): void {
    header('Content-Type: text/plain');
    echo "started\n";
    flush();
    usleep(500_000);
    echo "done\n";
});

// The client has its answer, and the code goes on.
$http->get('/early', function (): void {
    echo 'thanks';
    fastcgi_finish_request();
    usleep(500_000);
    echo 'nobody reads this';
    error_log('the work after the answer, for ' . $_GET['name']);
});

// Everything a request has, before and after waits, in its tasks and in a
// fiber of the app's own.
$http->get('/everything/{n}', function (): void {
    header('X-Name: ' . $_GET['name']);
    ob_start();
    echo $_GET['name'];
    usleep(1_000_000);
    echo ' ', $_SERVER['REQUEST_URI'], ' ', $_COOKIE['c'], ' ', filter_input(INPUT_GET, 'name');
    http_response_code((int) $_GET['status']);
    $task = async(function (): string {
        usleep(1000);
        header('X-Task: ' . $_GET['name']);
        return $_GET['name'];
    });
    echo ' ', await($task);
    $fiber = new Fiber(function (): void {
        echo ' ', $_GET['name'];
        Fiber::suspend();
        echo ' ', $_GET['name'];
    });
    $fiber->start();
    usleep(1000);
    $fiber->resume();
    exit(' ' . ob_get_length());   // the buffer that is open goes out with the page
});

// Nothing of a page that failed is sent, and the next request finds none of it.
$http->get('/broken', function (): void {
    header('X-Page: broken');
    setcookie('seen', 'broken');
    ob_start();
    echo 'half a page';
    throw new RuntimeException('the rest of the page');
});
$http->get('/endless', function (): void {
    header('X-Page: endless');
    echo 'half a page';
    while (true) {
        $_GET['n'] = 1 + ($_GET['n'] ?? 0);
    }
});
$http->get('/clean', fn (): array => [headers_list(), http_response_code(), headers_sent(), ob_get_level(), $_GET, $_POST, $_FILES]);

// exit() in a task ends the task. Where its result was waited for, there is none.
$http->get('/task', function (): string {
    try {
        return 'result: ' . json_encode(await(async(static fn () => exit(1))));
    } catch (Error $e) {
        return $e->getMessage();
    }
});

$http->serve();
