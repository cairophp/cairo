# A chat room with WebSockets

You will build a chat with rooms: a page that connects over a WebSocket, a
handler that checks who connects, and topics that deliver each message to
everyone in the room. Messages reach a thousand members as cheaply as two,
because Go hands them out, not PHP.

**You need:** Cairo ([Your first app](first-app.md) installs it) and a
browser.

## 1. The server

```php
<?php // server.php
use Cairo\App;
use Cairo\Http\{Request, Response, Topic, WebSocket};

$app = new App();
$http = $app->http(':8080');

$http->get('/', fn (): Response => Response::html(file_get_contents(__DIR__ . '/chat.html')));

$http->get('/rooms/{room}', function (Request $req): Response {
    $room = $req->param('room');
    $name = trim((string) $req->query('name'));
    if (!preg_match('/^[a-z0-9-]{1,32}$/', $room) || $name === '' || mb_strlen($name) > 20) {
        return Response::text("a room of a-z, 0-9 and -, and a name of 1 to 20 characters\n", 422);
    }
    $topic = "room.$room";

    return Response::websocket(function (WebSocket $ws) use ($topic, $name): void {
        $ws->subscribe($topic);
        Topic::publish($topic, json_encode(['system' => "$name joined"]));
        try {
            while (($message = $ws->receive()) !== null) {
                $text = trim($message->data);
                if ($text !== '' && mb_strlen($text) <= 500) {
                    Topic::publish($topic, json_encode(['from' => $name, 'text' => $text]));
                }
            }
        } finally {
            Topic::publish($topic, json_encode(['system' => "$name left"]));
        }
    }, maxMessage: 4096);
})->noTimeout();

return $app;
```

What each part does:

- **The route's handler runs first, as for any request.** It checks the
  room and the name, and only `Response::websocket()` turns the connection
  into a WebSocket. A real app checks the session or a token here and
  answers 401 instead.
- **The socket's handler runs in the request's fiber** for as long as the
  socket is open. `receive()` waits, suspending only this fiber, and
  returns `null` once the client has gone.
- **`subscribe()` and `Topic::publish()`** do the fan-out. A message is
  published once, and Go writes it to every socket subscribed to the room,
  this one included: no PHP loop over members, and no member's slow
  connection holds the others up.
- **Limits.** `maxMessage: 4096` closes a socket that sends more in one
  message; the handler also bounds a message to 500 characters before it
  publishes. A text message that is not UTF-8 never reaches PHP.
- **`noTimeout()`**: a socket is meant to stay, and a server deadline would
  end it.

The browser's `Origin` must be the page's own host, so another site cannot
open a socket with your users' cookies. Give `origins:` to
`Response::websocket()` to allow others.

## 2. The page

```html
<!-- chat.html -->
<!doctype html>
<meta charset="utf-8">
<title>Chat</title>
<form id="join">
  <input id="room" value="lobby" required> <input id="name" placeholder="Your name" required>
  <button>Join</button>
</form>
<ul id="log"></ul>
<form id="say" hidden><input id="text" autocomplete="off" required> <button>Send</button></form>
<script>
  const $ = (id) => document.getElementById(id);
  let ws;
  $('join').onsubmit = (e) => {
    e.preventDefault();
    const url = `ws://${location.host}/rooms/${encodeURIComponent($('room').value)}?name=${encodeURIComponent($('name').value)}`;
    ws = new WebSocket(url);
    ws.onmessage = (m) => {
      const msg = JSON.parse(m.data);
      const li = document.createElement('li');
      li.textContent = msg.system ?? `${msg.from}: ${msg.text}`;
      $('log').append(li);
    };
    ws.onopen = () => { $('join').hidden = true; $('say').hidden = false; $('text').focus(); };
    ws.onclose = () => { $('say').hidden = true; $('join').hidden = false; };
  };
  $('say').onsubmit = (e) => { e.preventDefault(); ws.send($('text').value); $('text').value = ''; };
</script>
```

Note `textContent`: a message is shown as text, never as HTML, so nobody
can put a script into the others' pages.

```sh
cairo serve server.php
```

Open `http://localhost:8080/` in two windows, join the same room with two
names, and talk. Close one window: the other says that name left.

## 3. Messages from the server side

Anything can publish to a room, not only its members: a route, a task, a
job's result. An announcement for every open room is one call per room:

```php
$http->post('/rooms/{room}/announce', function (Request $req): Response {
    // check that the caller may announce: an admin's session or a token
    $sent = Topic::publish('room.' . $req->param('room'), json_encode(['system' => $req->body()]));
    return Response::json(['delivered_to' => $sent]);
});
```

`Topic::publish()` returns how many clients listened, and never waits for
them. A client that reads more slowly than its room talks is dropped once
64 messages wait for it; the page above reconnects when the user joins
again (a real page would reconnect by itself, with a short delay).

## 4. How far one server goes

A socket holds its fiber while it waits in `receive()`: about 24 KB of PHP
memory (60 KB of the process in all) and no CPU. PHP's `memory_limit`
counts per PHP thread, so with the default of 128M a thread holds about
5,300 sockets; raise it in `php.ini` for more. The process needs a file descriptor per connection
(`ulimit -n`). Topics are the process's: two servers behind a load balancer
do not share their rooms. Rooms that span servers need a message bus
between them (Redis pub/sub, NATS), which Cairo does not provide; or route
all members of a room to the same server.

## What you built, and where to go next

A chat with rooms, checked input, a fan-out that costs PHP one call per
message, and announcements from the server side.

- One-way feeds that cost no fiber per client:
  [Stream an export and push live updates](live-updates.md).
- The details: [WebSockets and topics](websockets.md) (limits, close
  codes, what a socket costs), [Middleware](middleware.md).
- `examples/websocket` in the Cairo repository is a runnable server with
  each of these.
