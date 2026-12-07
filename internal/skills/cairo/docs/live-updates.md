# Stream an export and push live updates

Some answers should not wait until they are whole: a CSV export of a
million rows, a progress feed, news that a browser shows as it happens. You
will build three of them on one server: an export that streams in
constant memory, a Server-Sent Events feed that a PHP fiber writes, and an
announcements feed that thousands of browsers can follow with no PHP
running for them at all.

**You need:** Cairo ([Your first app](first-app.md) installs it) and a
browser, or `curl -N`, which prints a stream as it arrives.

## 1. A CSV export that streams

```php
<?php // server.php
use Cairo\{App, Middleware};
use Cairo\Http\{Events, Request, Response, Stream, Topic};

$app = new App();
$http = $app->http(':8080');
$http->use(Middleware::timeout(30));

/** Stands in for a query that yields rows one at a time. */
function orders(int $count): Generator
{
    for ($id = 1; $id <= $count; $id++) {
        yield ['id' => $id, 'customer' => "customer $id", 'total' => $id % 97 * 1.5];
    }
}

$http->get('/export/orders.csv', fn (): Response => Response::stream(
    function (Stream $out): void {
        $out->write("id,customer,total\n");
        $csv = fopen('php://memory', 'w+');
        $n = 0;
        foreach (orders(1_000_000) as $row) {
            fputcsv($csv, $row, escape: '');
            if (++$n % 1000 === 0) {          // write in pieces of 1,000 rows
                rewind($csv);
                $out->write(stream_get_contents($csv));
                ftruncate($csv, 0);
                rewind($csv);
            }
        }
        rewind($csv);
        $out->write(stream_get_contents($csv));
    },
    headers: [
        'Content-Type' => 'text/csv',
        'Content-Disposition' => 'attachment; filename="orders.csv"',
    ],
));

return $app;
```

```sh
cairo serve server.php
curl -s localhost:8080/export/orders.csv | head -3
curl -s localhost:8080/export/orders.csv | wc -l      # 1000001
```

The client has the headers at once, then each `write()` as it is made. The
server never holds more than a piece of the file, so a million rows cost
what a thousand do. Real exports read from a database cursor in the same
way (`PDOStatement::fetch()` in a loop).

What to know about a stream:

- It runs in the request's fiber, so it can wait (for the next rows) and
  other requests run meanwhile.
- `write()` returns at once while Go has room; behind a client that reads
  slowly it waits, so a slow client slows only its own export.
- A client that leaves ends it: the next `write()` throws
  `Cairo\Context\Canceled`, which you let go.
- The request's deadline (here 30 seconds) still applies. An export that
  takes longer needs a longer one, or none: `->noTimeout()` on the route.

## 2. A feed of events, written by PHP

Server-Sent Events are a stream the browser understands: `new
EventSource(url)` connects, gets events, and connects again by itself when
the connection drops. Add a page and a route that sends the server's clock
every second, before `return $app;` (the page's news list fills in step 3):

```php
$http->get('/', fn (): Response => Response::html(<<<'HTML'
    <!doctype html>
    <title>Live</title>
    <p>Server time: <b id="clock">…</b></p>
    <ul id="news"></ul>
    <script>
      const feed = new EventSource('/clock');
      feed.addEventListener('tick', (e) => document.getElementById('clock').textContent = e.data);
      const news = new EventSource('/news');
      news.addEventListener('news', (e) => {
        const li = document.createElement('li');
        li.textContent = JSON.parse(e.data).text;
        document.getElementById('news').prepend(li);
      });
    </script>
    HTML));

$http->get('/clock', fn (Request $req): Response => Response::events(function (Events $events): void {
    $events->retry(2000);                         // reconnect after 2 s if the connection drops
    while (true) {
        $events->send(gmdate('H:i:s'), event: 'tick');
        Cairo\sleep(1);
    }
}))->noTimeout();
```

Open `http://localhost:8080/` and the clock ticks. With `curl -N
localhost:8080/clock` you see the wire format:

```
retry: 2000

event: tick
data: 09:41:07

event: tick
data: 09:41:08
```

Each client of `/clock` is a fiber that sleeps between two events: about
50 KB of memory and no CPU while it waits, so one PHP thread holds thousands
of them. The loop ends when the client leaves, because `send()` and
`sleep()` throw `Context\Canceled` then. The route has `noTimeout()`: a feed
is meant to stay open, and the server's deadline would end it after 30
seconds.

## 3. One message to every listener: topics

The clock is written for each client by its own fiber. News is the same for
everybody, so it should be published once and delivered by Go. That is
what topics are: `Topic::publish()` sends a message to every client that
listens to a topic, and `Response::eventsFrom()` makes a request a listener
whose fiber ends at once. Add two more routes:

```php
// Each browser that opens / listens here; no PHP runs for it afterwards.
$http->get('/news', fn (): Response => Response::eventsFrom('news'));

// Anyone with the token may post news, which every listener gets at once.
$http->post('/news', function (Request $req): Response {
    $token = (string) getenv('NEWS_TOKEN');
    if ($token === '' || !hash_equals($token, (string) $req->header('Authorization'))) {
        return Response::json(['error' => 'not allowed'], 403);
    }
    $input = json_decode($req->body(), true);
    $text = is_array($input) ? trim((string) ($input['text'] ?? '')) : '';
    if ($text === '' || strlen($text) > 280) {
        return Response::json(['error' => 'text: 1 to 280 characters'], 422);
    }
    $listeners = Topic::publish('news', json_encode(['text' => $text]), event: 'news');
    return Response::json(['delivered_to' => $listeners]);
});
```

```sh
NEWS_TOKEN='Bearer change-me' cairo serve server.php
```

Open the page in two browser windows, then publish:

```sh
curl localhost:8080/news -H 'Authorization: Bearer change-me' -d '{"text":"Hello, everyone"}'
# {"delivered_to":2}
```

Both pages show it at once. The handler of `GET /news` decides who may
listen to what (check a session or a token there, as for any route) and
returns; Go keeps the connection and writes the events. A listener costs no
fiber, so one server holds as many as it has file descriptors and memory
for.

Topics live in the process: a message reaches the clients of this server
only, and a client that was not connected when it was published does not
get it. For history, so that a client that comes back gets what it missed,
for updates only some users may see, and for other programs that publish,
use the [Mercure hub](mercure-notifications.md).

## 4. Which one to use

| You want | Use | A client costs |
|---|---|---|
| A large answer, sent as it is made | `Response::stream()` | its request, until the answer ends |
| Events that differ per client (progress of its own job, its own prices) | `Response::events()` | a fiber, about 50 KB, no CPU while it waits |
| The same events for many clients | `Response::eventsFrom()` and `Topic::publish()` | no fiber; Go writes the events |
| Two-way messages (chat, games, collaboration) | [WebSockets](chat-room.md) | a fiber, or none for what topics deliver |
| History for clients that come back, private updates, other programs that publish | [Mercure](mercure-notifications.md) | none in PHP |

## Where to go next

- Two-way messages: [A chat room with WebSockets](chat-room.md).
- Behind nginx or another proxy, turn its buffering off for these routes
  (`Response::events()` already sends `X-Accel-Buffering: no` for nginx).
- The details: [Streamed answers, Server-Sent Events and files](streaming.md),
  [WebSockets and topics](websockets.md#topics).
