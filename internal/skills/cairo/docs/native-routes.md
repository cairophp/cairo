# Native routes: HTTP routes that Go or Rust answers

A native route is an HTTP route that a handler of your app, compiled into
the `cairo` binary, answers by itself. No PHP thread runs for its requests
and no framework sees them. The route names its language where you
declare it, so whoever reads `server.php` knows which language answers.

```go
// chirps/routes.go
package chirps

import (
	"net/http"

	"github.com/cairophp/cairo"
)

func init() {
	cairo.Route("chirps.feed", http.HandlerFunc(feed))
}

func feed(w http.ResponseWriter, r *http.Request) {
	page := r.URL.Query().Get("page")
	rows, err := db.QueryContext(r.Context(), "select ... limit 50 offset ?", offset(page))
	if err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	w.Header().Set("Content-Type", "application/json")
	writeFeed(w, rows)
}
```

```php
use Cairo\Http\{GoRoute, Request, Response, Server};

$http = new Server(':8080');
$http->get('/api/v1/chirps', new GoRoute('chirps.feed'));
$http->get('/', fn (Request $req) => new Response(200, [], 'PHP answers this one'));
```

`examples/native` in the Cairo repository has one: `/near/{point}`, which
Go answers from the same data that `/nearest` reads through PHP. A route
in Rust is the same in `server.php` with `RustRoute`: see
[Rust routes](#rust-routes).

## When to use one

Use a native route for a hot route whose answer needs nothing of your
framework: a feed, a lookup, a health check of your own, a webhook that
only stores what it gets. The request skips PHP, and so it skips the
framework's middleware, sessions and authentication too.

When the route needs those, keep it in PHP and call a
[native function](native-functions.md) from its controller: the framework
does its part, and Go does the heavy part.

## The handler

A Go route is a plain `net/http` handler, `cairo.Route(name, handler)`,
called from `init()`, so any handler you have works, a router such as chi
inside it too.

- **Path parameters** are `r.PathValue("id")` for a route declared as
  `/chirps/{id}`. Cairo's router is Go's `http.ServeMux`, so its patterns
  are the router's: `{name}` is one segment and `{name...}` the rest of the
  path. A parameter that would leave its place (an encoded `/`, a `..`) is
  answered 404 before the handler runs, as for a PHP route.
- **The context** `r.Context()` ends when the client leaves and at the
  route's timeout (`Middleware::timeout()`), so pass it to every query and
  call.
- **The body** is limited by php.ini's `post_max_size`, as a PHP route's
  is: a longer one is answered 413.
- **A panic** answers 500 and is logged with the route's name; the server
  goes on.
- **Names** are those of native functions: lowercase words of letters,
  digits and `_`, joined by dots, 64 bytes at most. A route and a function
  may have the same name.

The request is a client's: check every part of it as you would in PHP.

## Rust routes

A Rust route is a function of your library from a request to a response,
registered with `route` in `cairo::module!`. The request and the response
are the types of the [`http`](https://docs.rs/http) crate with the body as
bytes: `cairo::Request` is `http::Request<Vec<u8>>`, `cairo::Response` is
`http::Response<Vec<u8>>`, and `cairo::http` is the crate itself.

```rust
// src/orders.rs
use cairo::http::{header, StatusCode};

pub fn show(ctx: &cairo::Context, req: cairo::Request) -> cairo::Response {
    let Some(id) = cairo::param(&req, "id").and_then(|v| v.parse::<u64>().ok()) else {
        return cairo::http::Response::builder()
            .status(StatusCode::NOT_FOUND)
            .body(Vec::new())
            .unwrap();
    };
    let order = load(ctx, id); // check ctx.done() in a long loop
    cairo::http::Response::builder()
        .header(header::CONTENT_TYPE, "application/json")
        .body(serde_json::to_vec(&order).unwrap())
        .unwrap()
}

// src/lib.rs
cairo::module! {
    route "orders.show" => orders::show,
}
```

```php
use Cairo\Http\RustRoute;

$http->get('/api/orders/{id}', new RustRoute('orders.show'));
```

- **Path parameters** are `cairo::param(&req, "id")`, decoded. A parameter
  that is not UTF-8 has no `&str`, and is answered 400 before the function
  runs.
- **The request** has its method, its target (`req.uri()`: the path and
  the query), its HTTP version, its headers (with `host`) and its body.
  The target is the request line's as the client sent it: a client can
  send one in absolute form (`GET http://other.example/x HTTP/1.1`), and
  then `req.uri()` has an authority that is not the `host` header. Take the
  host from the `host` header, which the server checked, never from
  `req.uri().authority()`.
  The body comes whole, so Cairo reads it first, as it reads one for PHP:
  within `post_max_size` (413 past it) and within the bodies the server
  holds in memory at a time (`maxBodies()`, 503 past it). It counts there
  twice while the function runs, once for the server's copy and once for
  the function's own, and once while the call waits for a place. So a
  server with a Rust route needs a `maxBodies()` of twice `post_max_size`
  at least, and does not start with less: its largest body would be
  refused whenever it came. The answer is not counted there, as a PHP
  route's is not: a route that answers with the body it was given holds
  it twice more until it is sent.
- **The response**'s status, headers and body are sent as they are. Cairo
  writes the length: a `content-length` header of yours is left out.
- **It runs as a function that waits does**: on a thread of its own,
  while no PHP thread is held, at most 64 at once (`CAIRO_NATIVE_WAITS`,
  shared with the functions that wait). The context's `done()` and
  `deadline()` tell the function when the client left or the timeout
  passed; nothing interrupts it, and what it answers then is sent if
  anyone still reads it. A request that waited for one of the 64 places
  until its timeout is answered 504, as a PHP route's is.
- **A panic** answers 500 and is logged with the route's name.

`examples/native-rust` has one: `/badge/{up}/{total}`, an SVG of the
uptime, answered in Rust.

## What runs around it

What Cairo does in Go runs around a native route, as around any route:

- the middleware of `$http->use()`,
- `$http->metrics()` and the traces, labelled with the route's pattern,
- the route's timeout, and `->noTimeout()` on the route,
- `compress()`,
- TLS and HTTP/2.

What PHP does does not run: your framework, its middleware, its sessions
and its authentication. A route that needs a user checks the request's
token itself. `->cache()` and `->streamBody()` act on what PHP answers or
reads, so a native route refuses them: its handler caches and reads its
body as it likes.

## Checked at start

The class you declare the route with is its language. Cairo checks it
against the binary before it listens, and does not start when:

- the binary has no route of that name: `this binary has no go route
  chirps.feed (cairo funcs lists them)`,
- the route of that name is the other language's: `chirps.feed is a rust
  route, not a go one: declare it with RustRoute, not GoRoute`,
- `->cache()` or `->streamBody()` follows it.

`cairo funcs` lists the routes of a binary after its functions:

```text
$ cairo funcs
...
chirps.feed  go route    new Cairo\Http\GoRoute('chirps.feed')
orders.show  rust route  new Cairo\Http\RustRoute('orders.show')
```

## In Laravel and Symfony

A framework app served through its runtime has no `server.php` of its own,
so the runtime runs a file of the app with the server as `$http`, before
the framework's fallback route:

- Laravel ([cairophp/laravel](https://github.com/cairophp/laravel), 0.5 or
  newer, both modes of the Octane driver too): `routes/cairo.php`, beside
  Laravel's own route files.

  ```php
  <?php

  use Cairo\Http\GoRoute;
  use Cairo\Http\RustRoute;

  /** @var Cairo\Http\Server $http */
  $http->get('/api/v1/chirps', new GoRoute('chirps.feed'));
  $http->get('/api/v1/chirps/{chirp}', new RustRoute('chirps.show'));
  ```

- Symfony ([cairophp/symfony-runtime](https://github.com/cairophp/symfony-runtime)):
  `config/cairo.php`, which returns a function of the server, as Symfony's
  own PHP configuration files return a function of their configurator.

  ```php
  <?php

  use Cairo\Http\GoRoute;
  use Cairo\Http\Server;

  return static function (Server $http): void {
      $http->get('/api/posts', new GoRoute('posts.feed'));
  };
  ```

A framework route with the same method and path is never reached, and the
server says so in its log as each thread starts.

## Building a binary with your routes

Routes are built in as native functions are: a Go module that calls
`cairo.Route()` from `init()`, or the Rust library that registers them,
compiled into the binary by the builder image (`--with-rust` for Rust).
See
[Building a binary with your functions](native-functions.md#building-a-binary-with-your-functions).
