# Native functions: Go code that PHP calls

**New in Cairo 0.14.**

A native function is code of your app in a compiled language, built into
the `cairo` binary and called from PHP by its name. The language is Go,
on this page, or Rust: see [Native functions in Rust](native-functions-rust.md).
Use one for what PHP is slow at or has no library for: a tight loop
over numbers, an image, a parser, a client of a service that only has a Go
SDK.

```go
// geo/geo.go
package geo

import (
	"context"

	"github.com/cairophp/cairo"
)

type Points struct {
	From Point `json:"from"`
	To   Point `json:"to"`
}

func init() {
	cairo.QuickFunc("geo.distance", func(in Points) (float64, error) {
		return haversine(in.From, in.To), nil
	})
	cairo.Func("geo.geocode", func(ctx context.Context, in Query) (Place, error) {
		return askTheGeocoder(ctx, in.Q)
	})
}
```

```php
use function Native\Geo\distance;
use function Native\Geo\geocode;

$km = distance(from: $cairo, to: $alexandria);
$place = geocode(q: 'Cairo');
```

Each function is a PHP function of its own, in the namespace `Native\`
(from Cairo 0.15; [Calling a function](#calling-a-function)).
`Cairo\Native::call('geo.distance', ['from' => $cairo, 'to' => $alexandria])`
calls the same function by its registered name, as in 0.14.

The other direction is on this page too: your Go code calls PHP, by the
name of a handler that `server.php` declares
([Go calls PHP](#go-calls-php-handlers)).
And a route can be Go's alone, with no PHP between the client and your Go
code: see [Native routes](native-routes.md).

`examples/native` in the Cairo repository is this app, with its tests, and
the guide [Go and PHP in one app](go-and-php.md) builds another one
step by step: an uptime monitor on PostgreSQL that uses both directions.

## Two kinds of function

| | `cairo.Func` | `cairo.QuickFunc` |
|---|---|---|
| For | Anything that may wait: a query, a call to a service, a file, a lock, a long computation | What only computes, or reads what the process has in memory |
| Runs | On a goroutine, while the fiber that called is suspended | On the PHP thread that called |
| The thread meanwhile | Serves its other requests | Runs nothing else |
| Signature | `func(ctx context.Context, in In) (Out, error)` | `func(in In) (Out, error)` |
| A call costs | 1.4 to 2.2 µs when it is alone on its thread | 0.12 µs with no arguments or with numbers alone, 0.37 µs with two points of two floats |

Those times are around the function's own, for a call of the function's
own PHP function, measured on one thread of a cloud VM; larger arguments
and results take longer to cross (an order of eleven fields with a list of
lines, in and out: 1.2 µs for a quick function). Through `Native::call()`
a quick call costs 0.03 to 0.1 µs more: the name is looked up and the
arguments are an array first. Where every parameter and the result are
numbers or bools, nothing is packed at all.

A `Func` gets the context of the request that called it. It ends at the
request's deadline, when its client leaves, and when the PHP context that
the call was made under is canceled or times out
(`$ctx->withTimeout(2)->run(...)`), and PHP then gets that context's
exception (`Cairo\Context\DeadlineExceeded`, `Canceled`) whatever the
function returns. Pass `ctx` to everything that waits. A function that goes
on past the end of its context holds neither the client, which has its
answer at the deadline, nor the thread; it keeps its goroutine and the
fiber that called it until it returns.

A `QuickFunc` has no context because there is nothing in it to end: it
must not wait. One that does holds its PHP thread, with every request on
it, as blocking PHP code does.

Where PHP code is not in a fiber of a request (the declare phase of
`server.php`, an `offload()` job, a script of `cairo php` with one fiber),
a `Func` is called on the thread, which waits for it.

## Calling a function

**New in Cairo 0.15.** A binary makes a PHP function of each native
function when it starts, before any PHP code runs:

| Registered as | PHP function |
|---|---|
| `geo.distance` | `Native\Geo\distance()` |
| `billing.invoice_total` | `Native\Billing\invoice_total()` |
| `user_profile.orders.count` | `Native\UserProfile\Orders\count()` |

The words before the last are the namespace, written as PSR-4 writes one
(each word capitalized, its underscores dropped), and the last word is the
function, as you registered it. The namespace `Native\` belongs to the
binary: declare nothing of your own there.

The fields of the function's argument are the PHP function's parameters,
by their `json` names and in the order of the struct:

```go
type Invoice struct {
	Customer int64    `json:"customer"`
	Lines    []Line   `json:"lines"`
	Currency string   `json:"currency"`
	Coupon   *string  `json:"coupon"`
	Rounding string   `json:"rounding,omitempty"`
}

cairo.QuickFunc("billing.invoice_total", func(in Invoice) (float64, error) { ... })
```

```php
use function Native\Billing\invoice_total;

$total = invoice_total($customerId, $lines, 'EGP');
$total = invoice_total(customer: $customerId, lines: $lines, currency: 'EGP', coupon: 'TEN');
```

PHP checks such a call as it checks a call of any function, before Go
runs: how many arguments, their names, and their types, by the rules of
the calling file (`declare(strict_types=1)` or not). A wrong call is PHP's
own `TypeError` or `ArgumentCountError`, with the function and the
parameter in its message.

| Go field | PHP parameter |
|---|---|
| `bool` | `bool` |
| Any integer type | `int` |
| `float32`, `float64` | `float` |
| `string` | `string` |
| `[]byte` | `?string` |
| A struct | `object\|array` |
| A slice, a map | `object\|array\|null` |
| A pointer to one of these | The same, and `null` |
| `any`, `json.RawMessage` | `mixed` |

The fields at the end of the struct that are pointers or tagged
`omitempty` (or `omitzero`) may be left out, and `null` for one of them is
the same as leaving it out: the field keeps its zero value. An object for
a struct or a list is taken as `json_encode()` would take it.

The result has a PHP type too: `bool`, `int`, `float`, `string`, `array`
for a struct, a slice or a map, with `?` where Go can return `nil`, and
`mixed` where the Go type does not say what PHP gets (`any`, a `uint64`,
a type with `MarshalJSON` or `MarshalText`).

A function whose argument is no struct (a map, a slice, `any`), or is a
struct with more than 32 fields or with a field that PHP cannot name a
parameter by (`json:"first-name"`), has one parameter: the array that
`Native::call()` passes, as in `\Native\Tags\count(['a' => 1, 'b' => 2])`.

Three things to know:

- **A function is a function.** `distance(...)` as a closure,
  `'Native\Geo\distance'` as a callable string, `array_map()`,
  `function_exists()` and reflection all work, and the name is found
  whatever its case, as PHP's functions are.
- **A name that PHP reserves** for itself (`echo`, `list`, `print`, and so
  on) cannot be imported with `use function` or called unqualified. Call
  it by its full name, `\Native\Probe\echo()`, or register another word.
- **Two registered names that PHP would take for the same function**
  (`geo.Distance` is no name, but `user_profile.get` and
  `userprofile.get` are both `Native\UserProfile\get` to PHP) stop the
  binary when it starts, with a message that names both.

`Native::call()` stays, and the two answer alike: the same value, or the
same `NativeException`. Use it where the name is data, such as a table of
jobs in your own code. What `Native::call()` checks when the function
reads the array (the kind `arguments`), PHP checks at the call for a
function's own parameters.

### Editors and static analysis

The functions exist only in your binary, so an editor and PHPStan need to
be told of them. `cairo funcs --stubs DIR` writes them as PHP stubs, a
file for each namespace, in folders that follow the namespaces:

```console
$ cairo funcs --stubs stubs
stubs/Native/Billing/functions.php
stubs/Native/Geo/functions.php
```

```php
namespace Native\Geo;

/**
 * The native function geo.distance. It runs on the calling thread.
 *
 * @param array{lat: float, lng: float} $from
 * @param array{lat: float, lng: float} $to
 * @throws \Cairo\NativeException when the function fails
 */
function distance(array|object $from, array|object $to): float
{
}
```

Point your tools at that directory as you do at the
[stubs of Cairo's own API](ide.md) (PHPStan: `scanDirectories`), and write
them again when the Go code changes. Never `require` them: the binary has
the functions already, and PHP refuses to declare one twice.

## Arguments and results

A function takes one value and returns one. `Native::call($name, $args)`
passes an array, which is read into the argument's type as `encoding/json`
would read an object: by the fields' `json` tags, then by their names, with
unknown keys skipped. A call of the function's own PHP function passes the
same value, with its arguments as the array's keys. The result is written back by the same tags
(`omitempty`, `omitzero` and `-` included). No JSON text is made in either
direction, so a string may hold any bytes.

| PHP passes | It fills |
|---|---|
| An array with string keys | A struct, or a `map[string]T` |
| A list | A slice |
| An empty array | A struct, a map or a slice |
| An int | Any integer type that holds it, or a float |
| A float | A float, or an integer type when it is whole |
| A string | A `string` or a `[]byte` |
| `null` | The zero value |

An argument of type `any` gets `map[string]any`, `[]any`, `int64`,
`float64`, `string`, `bool` and `nil`. A value that does not fit (a string
for a number, an integer too large for an `int8`) fails the call with the
kind `arguments` before the function runs.

| Go returns | PHP gets |
|---|---|
| A struct | An array with string keys, in the order of the fields |
| A map with string or integer keys | An array, keys in order |
| A slice or an array | A list |
| A `nil` slice or map | `[]` |
| A `string`, a `[]byte` | A string (a `nil` `[]byte` is `null`) |
| An integer | An int; a `uint64` beyond PHP's int is a float |
| A float, a bool | A float, a bool |
| A `nil` pointer or interface | `null` |
| A type with `MarshalJSON` | What its JSON text decodes to (`time.Time`: a string) |
| A type with `MarshalText` | That string |

Values nest 64 levels at most, and a channel or a function has no form in
PHP: such a result fails the call with the kind `internal`. A result is
PHP memory once it has crossed, so it counts against `memory_limit`: one
that does not fit fails its own call and nothing else.

## Failures

A failed call throws `Cairo\NativeException`. Its `kind` says what
happened, and PHP code decides by it:

```go
return Place{}, cairo.Error{Kind: "not_found", Message: "no such place"}
```

```php
try {
    $place = Native::call('geo.geocode', ['q' => $q]);
} catch (NativeException $e) {
    return match ($e->kind) {
        'not_found' => Response::json(['error' => 'no such place'], 404),
        default => throw $e,
    };
}
```

| `kind` | When |
|---|---|
| The function's own | It returned a `cairo.Error` with that `Kind` (wrapped with `%w` too) |
| `error` | It returned any other error |
| `arguments` | The arguments do not fit the function's type |
| `unknown` | The binary has no function of that name |
| `internal` | The function panicked, or its result could not cross |

A function that panics fails its own call: the server logs the panic with
its stack and goes on, and PHP gets `internal` with a message that names
only the function.

## Names

A name is lowercase words of letters, digits and underscores, joined by
dots, 64 bytes at most: `geo.distance`, `billing.invoice_total`. Start it
with a word of your own so that two packages do not collide. Register from
`init()`: a name that is malformed or registered twice stops the binary
when it starts, with a message that says which.

`cairo funcs` lists what a binary has, with the PHP function of each:

```
$ cairo funcs
geo.distance  quick  geo.Points -> float64  Native\Geo\distance($from, $to)
geo.geocode   waits  geo.Query -> geo.Place  Native\Geo\geocode($q)
```

## Go calls PHP: handlers

Some work starts in Go and belongs to PHP: a message from a queue that
only has a Go client, a timer, a change that Go watches for. `server.php`
declares a handler by name, and your Go code calls it:

```php
use Cairo\Context;

$app->handle('orders.paid', function (array $order, Context $ctx) use ($orders): array {
    return ['ok' => $orders->markPaid((int) $order['id'])];
});
```

```go
func init() {
	cairo.OnStart(consume)
}

// consume runs beside the requests, from the server's start to its stop.
func consume(ctx context.Context) error {
	for msg := range queue.Messages(ctx) {
		call, cancel := context.WithTimeout(ctx, 10*time.Second)
		var res struct {
			OK bool `json:"ok"`
		}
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

`cairo.Call(ctx, name, in, out)` passes `in` as the handler's array, by
the rules of a function's result, and reads what the handler returns into
`out`, by the rules of a function's argument
([Arguments and results](#arguments-and-results)). `nil` for `in` is an
empty array, and `nil` for `out` drops the result. Both are copies:
nothing of PHP's memory is shared with Go. Return arrays and scalars: an
object crosses as its public properties and nothing more, so a model is
better turned into the array you mean (`toArray()`).

**A call runs as a request does.** The handler runs in a fiber of a PHP
thread, so a handler that waits suspends only itself: 50 calls whose
handlers each wait a second are answered by one thread in a second. It
gets a `Context` of its own, which ends when `ctx` ends: give `ctx` the
time a call may take, because a call has no other deadline. Past it the
handler is stopped as a request is, and `Call` returns the context's
error. The slow request log names a call `handler:orders.paid`, and a
call counts against `maxInFlight()`. In isolated and classic mode a call
takes a thread for itself, as a request does there, and in classic mode
it is a PHP request of its own.

**`cairo.OnStart(fn)`** registers what lives beside the requests. Call it
from `init()`. The function runs on a goroutine of its own once the server
has started, and its context ends when the server stops: return then. An
error it returns is logged, a panic too, and the server goes on. `cairo
php` starts no server and runs none of them.

### When a call fails

Every failure but the context's own is a `cairo.Error`, whose `Kind` says
what happened:

```go
var failed cairo.Error
if errors.As(err, &failed) && failed.Kind == "not_found" {
	// the handler threw new NativeException('not_found', ...)
}
```

| `Kind` | When |
|---|---|
| The handler's own | It threw `new Cairo\NativeException('not_found', 'no such order')` |
| `php` | It threw anything else. `Message` is the exception's message; the server's log has the trace |
| `unknown_handler` | `server.php` declares no handler of that name |
| `result` | What the handler returned does not fit `out`, or cannot cross (a resource) |
| `arguments` | `in` has no form in PHP (a channel, a function) |
| `reentrant` | The call could only wait for itself (below) |
| `not_running` | No server runs in this process: a test of your Go code, `cairo php` |
| `internal` | The PHP thread ended under the call |

A call whose `ctx` ended returns `ctx.Err()`, so
`errors.Is(err, context.DeadlineExceeded)` works as for any other call in
Go. A handler that an uncaught `Cairo\Context\DeadlineExceeded` of its
own ended returns `context.DeadlineExceeded` as well.

### Calling a handler from inside a function

A `Func` that PHP called may call a handler back: pass it the function's
own `ctx`.

```go
cairo.Func("report.build", func(ctx context.Context, in Query) (Report, error) {
	var rows []Row
	if err := cairo.Call(ctx, "report.rows", in, &rows); err != nil {
		return Report{}, err
	}
	return build(rows), nil
})
```

The request that called `report.build` waits for it, and the handler needs
a place to run meanwhile. In fiber mode there is one: the fiber is
suspended and its thread is free. Where there is none, the call is refused
at once with `reentrant`, because it would wait for itself:

| Called from | Fiber mode | Fiber mode with `maxInFlight()` | Isolated, classic |
|---|---|---|---|
| A goroutine of your own (`OnStart`, a consumer) | Runs | Runs | Runs |
| A `Func`, with its `ctx` | Runs | `reentrant` | `reentrant` |
| A `QuickFunc` | `reentrant` | `reentrant` | `reentrant` |

A `QuickFunc` holds its PHP thread, so it never calls a handler, and
neither does a `Func` where PHP called it outside a request's fiber and
the thread waits for it (an `offload()` job, the top of `server.php`). A
`Func` that calls with another context than its own (`context.Background()`) is
not told apart from a goroutine of your own: where the table says
`reentrant` such a call waits until the request that called the function
has ended, so always pass `ctx` on.

### What a call costs

Measured on one thread of a cloud VM, around the handler's own time: a
call that comes alone takes 50 µs, nearly all of it the two wake-ups of
threads that a request pays too when it finds its PHP thread asleep.
Calls that come together share them: 8 at a time were answered at
220,000 a second and 64 at a time at 390,000 a second, which is 2.5 to
4.5 µs of the thread for each. A handler is for work that is PHP's, not
for a value that Go needs in a tight loop: fetch that once and keep it in
Go, as `examples/native` does with the app's stores.

## Building a binary with your functions

The functions are part of the binary, so an app that has some runs a
binary of its own. The builder makes it: an image with the libraries, PHP
and Cairo's source of a release, which adds your Go modules and writes the
same static binary the release has, with them inside.

```sh
docker run --rm -v "$PWD:/app" ghcr.io/cairophp/cairo-builder:0.19-php8.6 \
  --with github.com/acme/geo@v1.4.0 --with /app/go/billing -o /app/bin/cairo
```

Run as root, the image's own user, `cairo-build` runs the build as the
user `builder` (uid 10001): an extension's configure and make and a Rust
crate's build script never run as root. The folders and files it is given
must be readable by that user, and only the binary is written where `-o`
says. `builder` cannot change root's PHP, its libraries or its tools, but
it can change the builder's own scripts (`cairo-build`, `build-static.sh`),
Cairo's Go source in the image and Go's build cache: in a Dockerfile of
your own, run no step as root after one that builds code you do not
trust as `builder`. A build that needs no network to fetch can also run with
`--network none`.

Or as a stage of your app's image:

```dockerfile
FROM ghcr.io/cairophp/cairo-builder:0.19-php8.6 AS build
COPY go/ /app/go/
RUN cairo-build --with github.com/acme/geo@v1.4.0 --with /app/go/billing -o /out/cairo

FROM ghcr.io/cairophp/cairo:0.19-php8.6
COPY --from=build /out/cairo /usr/local/bin/cairo
COPY --chown=cairo:cairo . /app
```

| Option | What it does |
|--------|--------------|
| `--with module@version` | Adds a module from where Go fetches modules. The version is a full one (`v1.4.0`, or a pseudo-version for a commit): `latest` or a branch would build another binary from the same command, and is refused |
| `--with /a/directory` | Adds the module whose `go.mod` is in that directory, by its absolute path inside the container |
| `-o FILE` | Where the binary is written |
| `--with-rust /a/directory` | Adds your library in Rust, in the images with Rust: see [Native functions in Rust](native-functions-rust.md#building-a-binary-with-your-library) |
| `--strict` | Builds nothing when a Go module that the build reaches has a known vulnerability |
| `--mercure` | Links the [Mercure hub](mercure.md) in (see below) |

The package at the root of each module is what the binary imports: its
`init()` registers the functions, and it imports the module's other
packages itself. There is an image for each PHP that a release ships, on
musl (`0.19-php8.6`: a fully static binary) and on glibc (`0.19-php8.6-gnu`:
the binary that [loads extensions](extensions.md)), for amd64 and arm64.

- **The builder's Cairo is the one you get.** Cairo is the main module of
  the build, so your module is compiled against the Cairo of the image's
  tag, whatever version of `github.com/cairophp/cairo` its `go.mod` asks
  for. Your module and Cairo share one version of each dependency they
  have in common; Go takes the newer, and the build fails when they do
  not fit.
- **What it checks.** Every `--with` value is checked by Go's own rules for
  a module path and a version before the first command runs. Go compiles a
  module without running its code, verifies each download against its
  public checksum database, and cannot be made to fetch another Go
  toolchain here. Before it builds, the builder looks for known
  vulnerabilities in the Go modules the binary reaches (`govulncheck`,
  Cairo's own modules included) and prints what it finds; `--strict` makes
  a finding, or a check that could not be made, the end of the build.
- **What a binary says of itself.** `cairo version` lists the modules that
  were added, each with its version and the checksum Go recorded, and
  `cairo funcs` the functions.

  ```console
  $ cairo version
  cairo v0.19.0
    github.com/acme/geo v1.4.0 h1:w5fcysjrx7yqtD/aO+QwRjYZOKnaM9Uh2b40tElTs3Y=
    example.com/billing => /app/go/billing
  ```
- **No Mercure hub unless you ask.** The hub is the one part of Cairo
  under the AGPL-3.0, and your code would be linked into one program with
  it. A binary of the builder leaves it out, and `$http->mercure()` then
  fails at start with a message that says so; `--mercure` links it in.
  Read the hub's license before you give such a binary, or a service that
  it runs, to others.
- **A private module** needs `GOPRIVATE` and your credentials for its host
  in the build. In a Dockerfile, pass them as a
  [build secret](https://docs.docker.com/build/building/secrets/)
  (`RUN --mount=type=secret,...`), never as a build argument or an `ENV`:
  those stay in the image's history. Go does not check a private module
  against the public checksum database, so its `go.sum` is what pins it.
- **Go code that needs a C library** needs its static library in the
  builder: add it in your stage (`RUN apk add ...` on musl,
  `apt-get install` on glibc) before `cairo-build`.

What you compile in is part of the server: it runs with the server's
rights, in its process, and a module's `init()` runs at every start of the
binary, `cairo php` and `cairo version` included. Add a module as you
would add a Composer package: one you trust, at a version you pinned.

Without Docker, in a checkout of Cairo's source, `GO_MODULES` does the
same for `scripts/build-static.sh`
(`GO_MODULES="github.com/acme/geo@v1.4.0" scripts/build-static.sh`), and
for a [native build](building.md) one file in `cmd/cairo` that imports
your package (`import _ "example.com/acme/geo"`) after `go get` of its
module.

## Security

- **Only registered names can be called.** `Native::call()` looks the name
  up among the functions of the binary and calls nothing else, so a name
  that comes from a request cannot reach anything Cairo runs internally.
  It is still your decision which of your functions a request may name:
  prefer a fixed name in the code over one from the client.
- **A function's own PHP function is made from the same list.** The
  functions under `Native\` are the registered ones and nothing else, they
  are made once when the binary starts, and PHP code cannot add to them or
  replace one.
- **Arguments are checked before your code runs.** They are decoded with
  every length checked against the data, nesting is limited, and a value
  of the wrong type fails the call. For a function's own parameters PHP
  makes that check itself, as for any function. Ranges and meanings are
  yours to check: what a struct field holds came from PHP, and often from
  a client.
- **A result is what its PHP type says.** PHP's compiler takes the
  declared return type of a function for true. Cairo checks every result
  against it, and one of another type fails the call with the kind
  `internal`.
- **Error texts reach PHP, not the client.** The message of an error is
  the `NativeException`'s message. Do not put into it what PHP code might
  echo and a client must not read, and answer clients with your own text.
- **Go reaches the handlers you declared, and nothing else of PHP.**
  `cairo.Call()` runs a name that `server.php` gave to `$app->handle()`.
  There is no way to name a PHP function, a class or a file from Go. What
  a handler gets is data, as a request's body is: check it as you would.
- **A handler's exception text reaches your Go code.** The `Message` of a
  `php` failure is the exception's message, for your logs. Do not send it
  on to a client.
- **A function is as trusted as Cairo itself.** It is native code in the
  server's process: it can read the process's memory and environment. Only
  compile in code you would run as the server.

## Limits

- Go only, and compiled in: a function cannot be added to a running binary
  or loaded from a shared library.
- A call passes values, not handles: a closure, a resource or an object
  with behavior does not cross, in either direction. Go calls PHP only
  through a handler that `server.php` declared.
- A handler call from inside a function works in fiber mode without
  `maxInFlight()` only
  ([Calling a handler from inside a function](#calling-a-handler-from-inside-a-function)).
- A classic app that is only `scripts()` is served without Cairo's PHP
  around each script. Declaring a handler gives that up: its requests then
  go through the scheduler, as those of any declared classic app do.
- One value in, one value out. A stream of results is a list.
- The namespace `Native\` is the binary's. A PHP file that declares a
  function there which the binary has is a fatal error (`Cannot redeclare
  function`), which is why the stubs are never included.
