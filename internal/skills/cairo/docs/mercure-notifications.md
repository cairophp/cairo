# Private notifications with the Mercure hub

You will send each signed-in user the updates of their own orders, live,
with the [Mercure](https://mercure.rocks) hub built into Cairo: a token per
user that says what they may hear, private updates published from PHP, and
a page that follows them with `EventSource`. Go serves every subscriber, so
an open page holds no PHP thread and no fiber.

**You need:** Cairo ([Your first app](first-app.md) installs it) and a
browser. If you only need the same events for everyone on one server,
[topics](live-updates.md#3-one-message-to-every-listener-topics) are
simpler; use Mercure for private updates, for history that a client which
comes back can catch up on, and for other programs that publish.

**The license.** The hub is the Mercure.rocks hub, licensed under the
AGPL-3.0, and the release binaries contain it. Read
[The Mercure hub](mercure.md) before you ship it, and build Cairo
without it when that does not suit you.

## 1. A secret for the tokens

The hub trusts tokens (JWTs) that your app signs with a key. Make a long
random one and give it to the server through the environment:

```sh
export MERCURE_KEY="$(head -c 32 /dev/urandom | base64)"
```

## 2. Signing a token

A subscriber's token names the hub, an expiry, and the topics its holder
may hear. Any JWT library makes one; for the guide, a function of a few
lines does:

```php
<?php // src/jwt.php
/** Signs $claims as a JWT with HS256, as the Mercure hub expects them. */
function jwt(array $claims, string $key): string
{
    $b64 = fn (string $s): string => rtrim(strtr(base64_encode($s), '+/', '-_'), '=');
    $head = $b64(json_encode(['alg' => 'HS256', 'typ' => 'at+jwt']));
    $body = $b64(json_encode($claims));
    return "$head.$body." . $b64(hash_hmac('sha256', "$head.$body", $key, true));
}

/** A token that lets its holder hear the updates of one topic, for an hour. */
function subscriberToken(string $site, string $topic, string $key): string
{
    return jwt([
        'iss' => $site,
        'aud' => "$site/.well-known/mercure",
        'exp' => time() + 3600,
        'authorization_details' => [[
            'type' => 'https://mercure.rocks/authorization-detail',
            'actions' => ['subscribe'],
            'topics' => [['match' => $topic]],
        ]],
    ], $key);
}
```

## 3. The server

```php
<?php // server.php
use Cairo\App;
use Cairo\Http\{Request, Response};

require __DIR__ . '/src/jwt.php';

$site = getenv('SITE') ?: 'http://localhost:8080';
$key = (string) getenv('MERCURE_KEY');
if (strlen($key) < 32) {
    throw new RuntimeException('set MERCURE_KEY to a random secret of 32 bytes or more');
}

$app = new App();
$http = $app->http(':8080');

$http->mercure()
    ->publicUrls([$site])                      // the hub answers for this host only
    ->issuer($site, subscriber: $key)          // trusts the tokens signed with the key
    ->cookie('mercure_token');                 // see "In production" below

/** Stands in for your login: the user id would come from the session. */
function currentUser(Request $req): ?int
{
    $id = (int) $req->query('user');
    return $id > 0 ? $id : null;
}

$http->get('/', function (Request $req) use ($site, $key): Response {
    $user = currentUser($req);
    if ($user === null) {
        return Response::text("sign in first: /?user=42\n", 401);
    }
    $topic = "$site/users/$user/orders";
    $token = subscriberToken($site, $topic, $key);
    $page = <<<HTML
        <!doctype html><meta charset="utf-8"><title>Your orders</title>
        <h1>Orders of user $user</h1><ul id="updates"></ul>
        <script>
          const url = new URL('/.well-known/mercure', location.origin);
          url.searchParams.append('match', '$topic');
          const updates = new EventSource(url, { withCredentials: true });
          updates.onmessage = (e) => {
            const order = JSON.parse(e.data);
            const li = document.createElement('li');
            li.textContent = 'Order ' + order.id + ': ' + order.status;
            document.getElementById('updates').prepend(li);
          };
        </script>
        HTML;
    return new Response(200, [
        'Content-Type' => 'text/html; charset=utf-8',
        'Set-Cookie' => "mercure_token=$token; Path=/.well-known/mercure; HttpOnly; SameSite=Strict",
    ], $page);
});

// Your back office: an order changes, and its owner hears it.
$http->post('/orders/{id}/ship', function (Request $req) use ($site): Response {
    $order = ['id' => (int) $req->param('id'), 'user' => 42, 'status' => 'shipped'];
    mercure_publish(
        "$site/users/{$order['user']}/orders",
        json_encode(['id' => $order['id'], 'status' => $order['status']]),
        private: true,                          // only for tokens that name the topic
    );
    return Response::json($order);
});

return $app;
```

```sh
cairo serve server.php
```

Open `http://localhost:8080/?user=42`, then ship an order:

```sh
curl -X POST localhost:8080/orders/1001/ship
```

"Order 1001: shipped" appears on the page at once. Open
`http://localhost:8080/?user=7` in another window: it hears nothing of user
42's orders, because its token names its own topic only, and the update is
private.

What happened:

- The page's token is in a cookie that only the hub's path receives, and
  that scripts cannot read (`HttpOnly`). `EventSource` sends it with the
  subscription.
- The hub answers at `/.well-known/mercure`, before your routes. It checked
  the token's signature, issuer, audience and expiry, and the topic it
  names.
- `mercure_publish()` hands the update to the hub in the same process: no
  HTTP and no token. Only the calling fiber waits, and only until the hub
  has queued the update for each subscriber.

A subscriber without a token gets 401. One with a token may subscribe to
any topic, but hears a private update only when its token names the
update's topic, which is why user 7 heard nothing. To let visitors without
a token hear the updates that are not private, add `->anonymous()` to the
hub.

## 4. Other programs that publish

A queue worker or another service publishes with a POST to the hub and a
token of its own. Give the hub a publisher key:

```php
$http->mercure()
    ->publicUrls([$site])
    ->issuer($site, publisher: getenv('MERCURE_PUBLISHER_KEY'), subscriber: $key)
    ->cookie('mercure_token');
```

and the worker signs a token with `'actions' => ['publish']` and the
topics it may publish to, then POSTs the form fields `topic`, `data` and
`private=on` to `/.well-known/mercure` with `Authorization: Bearer <token>`.
Inside Cairo's own handlers, `mercure_publish()` needs none of this.

## 5. Catching up after a disconnect

Without history, a client that was offline misses what was published
meanwhile. Keep the updates in a file and the browser catches up by itself:

```php
$http->mercure()
    ->publicUrls([$site])
    ->issuer($site, subscriber: $key)
    ->cookie('mercure_token')
    ->history(__DIR__ . '/var/mercure.db', size: 10_000);
```

`EventSource` sends the id of the last update it saw when it reconnects,
and the hub sends what came after, also after a restart of the server.

## In production

- **HTTPS, and the default cookie.** Drop `->cookie('mercure_token')`: the
  hub's default cookie, `__Secure-mercure_access_token`, travels over HTTPS
  only, which is what you want. Set the cookie under that name, with
  `Secure`. [Ship it](production.md) covers HTTPS.
- **Short-lived tokens**, made when the page asks for them, for the topics
  of the signed-in user only.
- **One process.** The hub's subscribers and history are this server's;
  several servers behind a load balancer are several hubs.
- **Limits.** A hub takes 10,000 subscriptions at once unless `limits()`
  says otherwise; past it a subscriber gets 429.
- **Metrics.** With `$http->metrics()` somewhere in the app, the hub's own
  (`mercure_subscribers_connected`, `mercure_updates_total`) are there too.

## Where to go next

- The details, every setting and the license: [The Mercure hub](mercure.md).
- Live updates without tokens: [Stream an export and push live updates](live-updates.md).
