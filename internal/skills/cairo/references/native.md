# Native functions: Go and Rust in the binary

An app can compile Go or Rust code into its own `cairo` binary and call it
from PHP as ordinary PHP functions in the namespace `Native\`. Go or Rust
can also call PHP handlers that `server.php` declares. Use it for CPU-bound
work PHP is slow at, or a library only Go/Rust has. Not for things PHP or
Cairo already do (HTTP, SQL, gRPC clients).

## Go

A Go module whose **root package** registers functions from `init()`:

```go
// go/geo/geo.go   (module example.com/geo; go get github.com/cairophp/cairo@v{{version}})
package geo

import (
	"context"

	"github.com/cairophp/cairo"
)

type Point struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

type Points struct {
	From Point `json:"from"`
	To   Point `json:"to"`
}

type Query struct {
	Q string `json:"q"`
}

type Place struct {
	Name string `json:"name"`
	At   Point  `json:"at"`
}

func init() {
	// Only computes: runs on the calling PHP thread (~0.1-0.4 µs). Must never wait.
	cairo.QuickFunc("geo.distance", func(in Points) (float64, error) {
		return haversine(in.From, in.To), nil
	})
	// May wait: runs on a goroutine, the fiber is suspended, the thread serves others.
	cairo.Func("geo.geocode", func(ctx context.Context, in Query) (Place, error) {
		p, ok, err := lookup(ctx, in.Q) // pass ctx to everything that waits
		if err != nil {
			return Place{}, err // PHP: NativeException kind "error"
		}
		if !ok {
			return Place{}, cairo.Error{Kind: "not_found", Message: "no such place"}
		}
		return p, nil
	})
}
```

```php
use Cairo\NativeException;
use function Native\Geo\{distance, geocode};

$km = distance(from: ['lat' => 30.04, 'lng' => 31.24], to: ['lat' => 31.2, 'lng' => 29.92]);
try {
    $place = geocode(q: 'Cairo');
} catch (NativeException $e) {
    if ($e->kind === 'not_found') { /* 404 */ }
    throw $e;
}
$same = Cairo\Native::call('geo.distance', ['from' => $a, 'to' => $b]);   // by name, when the name is data
```

- **Names**: lowercase words of letters, digits, `_`, joined by dots, ≤64
  bytes; prefix with your own word. `user_profile.orders.count` becomes
  `Native\UserProfile\Orders\count()`. Two names that PHP sees as one stop
  the binary at start. Don't declare your own code in `Native\`. A name that
  is a PHP keyword (`echo`, `list`) must be called fully qualified.
- **Parameters** = the argument struct's fields, by `json` name, in field
  order. Trailing pointer or `omitempty`/`omitzero` fields are optional
  (`null` = omitted). PHP checks count, names and types like any function
  (`strict_types` of the caller). A non-struct argument, >32 fields or an
  un-nameable field (`json:"first-name"`) gives one `array $args` parameter.
- **Types**: Go `bool`/ints/floats/`string` → PHP scalars; struct → `array|object`
  parameter; slice/map → `array|object|null`; `[]byte` → `?string`; `any` →
  `mixed`. Results: struct → array with string keys, slice → list, nil
  slice/map → `[]`, `uint64` past PHP int → float, `MarshalJSON`/`MarshalText`
  types → their JSON/text value. No JSON text is made either way.
- **Failure kinds** (`NativeException::$kind`): your `cairo.Error{Kind}`
  (also wrapped with `%w`), `error` (any other error), `arguments` (did not
  fit), `unknown`, `internal` (panic, logged with stack; the server goes on).
  Messages reach PHP: never put secrets in them, and never echo them to
  clients.
- A `Func` ends with the request's context (deadline, client left,
  `withTimeout()`/`cancel()` around the call): PHP gets the context's
  exception whatever Go returns. Outside a request fiber (top of
  `server.php`, `offload()`, a one-fiber `cairo php` script) a `Func` blocks
  the thread until it returns.
- Editors/PHPStan: `cairo funcs --stubs stubs` writes `stubs/Native/<Ns>/functions.php`;
  add to `scanDirectories`, **never require** them (`Cannot redeclare`).
- `cairo funcs` lists name, `quick`/`waits`, types and PHP signature.

## Go routes: an HTTP route that Go answers, with no PHP

```go
func init() { cairo.Route("chirps.feed", http.HandlerFunc(feed)) }   // plain net/http

func feed(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")                   // the route's {id}
	rows, err := db.QueryContext(r.Context(), "select ...", id)   // ends at the timeout or when the client leaves
	...
}
```

```php
use Cairo\Http\GoRoute;

$http->get('/api/chirps/{id}', new GoRoute('chirps.feed'));   // Go's server answers; no PHP thread
```

- The class names the language: `GoRoute` for `cairo.Route()`, `RustRoute`
  for Rust's. A name the binary lacks, or one of the other language, stops
  the server at start. `cairo funcs` lists routes as `go route`/`rust route`.
- Runs around it: `$http->use()` middleware, metrics, traces, the timeout,
  `compress()`, `post_max_size` (413). Does NOT run: PHP, the framework,
  its middleware, sessions, auth. Check tokens in the handler yourself.
- `->cache()` and `->streamBody()` are refused on it; `->noTimeout()` works.
- A panic answers 500 and is logged with the route's name.
- Use it for a hot route whose answer needs no framework (a feed, a lookup);
  keep a route that needs the framework's auth or middleware in PHP and
  call a native function from it instead.

## Rust routes: an HTTP route that Rust answers, with no PHP

```rust
fn show(ctx: &cairo::Context, req: cairo::Request) -> cairo::Response {
    let id = cairo::param(&req, "id").unwrap_or_default();   // the route's {id}
    // req.method(), req.uri(), req.headers(), req.body() (bytes); ctx.done() at the timeout
    cairo::http::Response::builder()
        .header("content-type", "text/plain")
        .body(format!("order {id}").into_bytes())
        .unwrap()
}

cairo::module! {
    route "orders.show" => show,
}
```

```php
$http->get('/api/orders/{id}', new Cairo\Http\RustRoute('orders.show'));
```

- `cairo::Request`/`cairo::Response` are `http::Request<Vec<u8>>` and
  `http::Response<Vec<u8>>` (`cairo::http` is the `http` crate). Cairo
  writes the length: a `content-length` header of the handler is dropped.
- Runs as a `waits` function: on a thread of its own, bounded by
  `CAIRO_NATIVE_WAITS` (64), told of the end by `ctx.done()`. A request
  still waiting for a place at its timeout gets 504.
- The body arrives whole: Cairo reads it first within `post_max_size`
  (413) and `maxBodies()` (503), as for a PHP route. It counts twice
  against `maxBodies()` while the function runs (the function gets its own
  copy), so `maxBodies()` must be twice `post_max_size` at least: the
  server does not start otherwise.
- A path parameter that is not UTF-8 is a 400 before the function runs; a
  panic is a 500, logged with the route's name.
- Same rules as Go routes otherwise: what runs around it, what is refused,
  no framework, no auth unless the function checks it.

## Go calls PHP: handlers

```php
// server.php
$app->handle('orders.paid', function (array $order, Cairo\Context $ctx) use ($orders): array {
    return ['ok' => $orders->markPaid((int) $order['id'])];   // return arrays and scalars
});
```

```go
func init() { cairo.OnStart(consume) }   // runs once the server started; ctx ends at stop

func consume(ctx context.Context) error {
	for msg := range queue.Messages(ctx) {
		call, cancel := context.WithTimeout(ctx, 10*time.Second)   // the call's only deadline
		var res struct{ OK bool `json:"ok"` }
		err := cairo.Call(call, "orders.paid", Paid{ID: msg.OrderID}, &res)
		cancel()
		if err != nil {
			slog.Error("orders.paid", "err", err)
			continue
		}
		msg.Ack()
	}
	return nil
}
```

- A call runs like a request: in a fiber, counted by `maxInFlight()`, named
  `handler:orders.paid` in the slow log. ~50 µs alone; batches share cost.
- Error kinds (`var f cairo.Error; errors.As(err, &f)`, then `f.Kind`): the handler's own (it threw
  `new Cairo\NativeException('not_found', '...')`), `php` (any other
  exception), `unknown_handler`, `result`, `arguments`, `reentrant`,
  `not_running` (no server: tests, `cairo php`), `internal`. A context end
  returns `ctx.Err()`.
- From inside a `Func`, call with the function's own `ctx`. It works in
  fiber mode without `maxInFlight()`; otherwise, and from a `QuickFunc`
  always, it is refused as `reentrant`. Never use `context.Background()`
  there.
- A classic app that is only `scripts()` loses its fast path once it
  declares a handler.

## Rust

```toml
# rust/Cargo.toml
[package]
name = "monitor"
version = "0.1.0"
edition = "2021"

[lib]
crate-type = ["staticlib"]

[dependencies]
cairo = { git = "https://github.com/cairophp/cairo", tag = "v{{version}}" }   # the builder's release
serde = { version = "1.0", features = ["derive"] }
```

```rust
// rust/src/lib.rs
use serde::{Deserialize, Serialize};

#[derive(Deserialize)]
pub struct Counts { up: i64, total: i64 }

fn uptime(c: Counts) -> Result<f64, cairo::Error> {
    if c.total <= 0 {
        return Err(cairo::Error::new("invalid", "total is at least 1"));
    }
    Ok(100.0 * c.up as f64 / c.total as f64)
}

#[derive(Deserialize)]
pub struct Target { host: String, port: u16, timeout_ms: Option<u64> }

#[derive(Serialize)]
pub struct Check { up: bool, ms: f64 }

fn check(ctx: &cairo::Context, t: Target) -> Result<Check, cairo::Error> {
    let limit = ctx.remaining().unwrap_or(std::time::Duration::from_secs(2));
    connect(&t, limit)   // bound every wait by remaining(); poll ctx.done() in long loops
}

cairo::module! {
    quick "monitor.uptime" => uptime,
    waits "monitor.check" => check,
}
```

```php
use function Native\Monitor\{check, uptime};
$pct = uptime(up: 998, total: 1000);
$db = check('10.0.0.5', 5432, timeout_ms: 500);   // ['up' => true, 'ms' => 1.8]
```

- `cairo::module!` once per library; kinds `quick`, `waits`, and `start`
  (`fn(&cairo::Context) -> Result<(), E>`, runs beside the server, like Go's
  `OnStart`).
- Rust 1.82+; keep `panic = "unwind"` (`abort` does not compile). A panic
  fails its call as `internal`.
- **Null is refused for a non-`Option` field** (unlike Go). Trailing
  `Option` fields are optional. Numbers that do not fit fail as `arguments`.
  `String` must be UTF-8; use `serde_bytes::ByteBuf` for bytes. Results are
  typed only for numbers, bools, strings; others are `mixed`.
- A `waits` call is **not interrupted** when its context ends: bound waits
  with `ctx.remaining()` and check `ctx.done()`. At most 64 run at once
  (`CAIRO_NATIVE_WAITS`, 1 to 4096).
- Rust calls PHP with `cairo::call::<_, Out>(ctx, "name", &input)?` from
  `waits` or `start` functions (never `quick`). A Rust `waits` function
  called from such a handler is refused as `reentrant`.
- `cargo test` works on the library alone (it links without Cairo).

## Building the binary (builder image)

```sh
# Go modules
docker run --rm -v "$PWD:/app" ghcr.io/cairophp/cairo-builder:{{minor}}-php8.6 \
  --with /app/go/geo --with github.com/acme/billing@v1.4.0 -o /app/bin/cairo
# Rust (image tag ends in -rust); Go and Rust can go in one binary
docker run --rm -v "$PWD:/app" ghcr.io/cairophp/cairo-builder:{{minor}}-php8.6-rust \
  --with-rust /app/rust -o /app/bin/cairo
```

```dockerfile
FROM ghcr.io/cairophp/cairo-builder:{{minor}}-php8.6 AS build
COPY go/ /app/go/
RUN cairo-build --with /app/go/geo -o /out/cairo

FROM ghcr.io/cairophp/cairo:{{minor}}-php8.6
COPY --from=build /out/cairo /usr/local/bin/cairo
COPY --chown=cairo:cairo . /app
```

- Builder tags: `{{minor}}-php8.X` (static musl), `-gnu` (glibc, loads
  extensions), `-rust` / `-gnu-rust` with Rust. amd64 and arm64.
- `--with module@vX.Y.Z` needs a full version (no `latest`, no branch);
  `--with /abs/dir` takes a local module by absolute path in the container.
  `--with-rust /abs/dir` needs `Cargo.toml` **and a committed
  `Cargo.lock`** (built with `--locked`). One Rust package per binary.
- Your module is compiled against the builder's Cairo, whatever its
  `go.mod` says; the Rust crate's tag must match the builder's release or
  the binary refuses to start.
- `--strict` fails on known vulnerabilities (`govulncheck`, `cargo audit`);
  `--mercure` links the AGPL Mercure hub (left out otherwise).
- Private modules/crates: credentials as Docker build secrets, never
  `ARG`/`ENV`. C libraries your Go code needs: `apk add`/`apt-get install`
  in the build stage first.
- `cairo version` lists the added modules with checksums.
- Compiled code runs with the server's rights; a module's `init()` runs at
  every start (`cairo php` too). Add only code you trust, pinned.

## PHP extensions in the static binary

The builder compiles the `extensions` of an app's `cairo.lock` into the
binary, on the PHP and libraries it has: PHP's own that the release leaves
out, PECL packages, PIE packages (Packagist's type `php-ext`) and folders of
the app's. Each source is pinned and checked before it is unpacked:

```json
{"extensions": [
  {"name": "soap"},
  {"name": "mailparse", "pecl": "mailparse-3.2.2", "sha256": "<SHA-256 of the archive>"},
  {"name": "redis", "pie": "phpredis/phpredis", "version": "6.4.0RC3",
   "commit": "<40 hex>", "url": "https://api.github.com/repos/phpredis/phpredis/zipball/<commit>",
   "files": "h1:<hash of the unpacked files>", "options": ["--disable-redis-json"]},
  {"name": "hello", "path": "ext/hello", "options": ["--enable-hello"]}
]}
```

```dockerfile
FROM ghcr.io/cairophp/cairo-builder:{{minor}}-php8.6 AS build
COPY cairo.lock /app/cairo.lock
COPY ext/ /app/ext/
USER builder
RUN ["cairo-build", "fetch", "--extensions", "/app/cairo.lock"]
RUN --network=none ["cairo-build", "--extensions", "/app/cairo.lock", "-o", "/work/out/cairo"]
```

- `cairo-build fetch` (same arguments, no `-o`) does all that needs the
  network; the build after it in the same container needs none. Add
  `--with`/`--with-rust` to both for native functions in the same binary.
- Options are configure's own (`--enable-x`, `--with-x=value`), one each,
  and only those the extension declares. Extensions build in list order;
  one that needs another's headers comes after it.
- Refused: a Zend extension (Xdebug: use the `-trixie` image or the glibc
  binary), a PIE package that is not thread-safe or not for Linux, an
  extension the binary has already, and one that defines a name the binary
  defines (the build names both).
- C libraries an extension needs: `apk add` (`apt-get install` on `-gnu`)
  as root before `USER builder`, the static `.a` packages too.
- `--strict` stops on a Packagist advisory of a PIE package, and on one
  whose versions it cannot read (it may apply); PECL has no advisory feed. `cairo version` lists each extension with what pinned it.
