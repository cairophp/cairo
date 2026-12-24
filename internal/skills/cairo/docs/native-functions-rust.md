# Native functions in Rust

**New in Cairo 0.15.**

A [native function](native-functions.md) can be written in Rust as well as
in Go. Your Rust code is a library crate of your app. It is built on the
crate `cairo`, linked into the `cairo` binary, and PHP calls each of its
functions as a PHP function.

```rust
// src/lib.rs
use serde::{Deserialize, Serialize};

#[derive(Deserialize)]
pub struct Counts {
    up: i64,
    total: i64,
}

/// The share of checks that passed, in percent.
fn uptime(counts: Counts) -> Result<f64, cairo::Error> {
    if counts.total <= 0 {
        return Err(cairo::Error::new("invalid", "total is at least 1"));
    }
    Ok(100.0 * counts.up as f64 / counts.total as f64)
}

#[derive(Deserialize)]
pub struct Target {
    host: String,
    port: u16,
    timeout_ms: Option<u64>,
}

#[derive(Serialize)]
pub struct Check {
    up: bool,
    ms: f64,
}

/// Whether something accepts a connection there.
fn check(ctx: &cairo::Context, target: Target) -> Result<Check, cairo::Error> {
    connect(&target, ctx.remaining())
}

cairo::module! {
    quick "monitor.uptime" => uptime,
    waits "monitor.check" => check,
}
```

```php
use function Native\Monitor\check;
use function Native\Monitor\uptime;

$percent = uptime(up: 998, total: 1000);
$db = check('10.0.0.5', 5432, timeout_ms: 500);   // ['up' => true, 'ms' => 1.8]
```

Everything the page on [native functions](native-functions.md) says about
calling a function holds here too: the names, `Cairo\Native::call()`,
`cairo funcs`, the stubs for editors, the exceptions. This page is about
the Rust side.

`examples/native-rust` in the Cairo repository is this app, a small status
page, with its tests, and the guide
[Rust and PHP in one app](rust-and-php.md) builds another one step
by step, with a database.

## Your library

```toml
# Cargo.toml
[package]
name = "monitor"
version = "0.1.0"
edition = "2021"

[lib]
crate-type = ["staticlib"]

[dependencies]
cairo = { git = "https://github.com/cairophp/cairo", tag = "v0.19.0" }
serde = { version = "1.0", features = ["derive"] }
```

- The crate type is `staticlib`: the library becomes part of the binary.
- `cairo::module!` is written once in a library. It lists every function
  under the name PHP knows it by: lowercase words joined by dots, as for
  Go.
- The crate `cairo` needs Rust 1.82 or newer. It depends on `serde`,
  `serde_json` and `http` (the types of a [route](#routes)) and on
  nothing else.
- Take the crate from the tag of the release that builds your binary,
  as above. A library on the crate of 0.19.0 or older can end the server
  as it starts, with `fatal runtime error: out of TLS keys`, where a
  static binary with PHP 8.5 or newer runs about 38 PHP threads or more
  ([Limits](#limits)).
- Keep the default `panic = "unwind"`. A library built with
  `panic = "abort"` does not compile, because a panic would then end the
  whole server.

Your own `cargo test` works as for any crate. The library does not need
Cairo to link, so you test your functions as plain Rust functions.

## Two kinds of function

| | `waits` | `quick` |
|---|---|---|
| Signature | `fn(&cairo::Context, In) -> Result<Out, E>` | `fn(In) -> Result<Out, E>` |
| Runs on | a thread beside the PHP thread, while the fiber that called is suspended | the PHP thread that calls it |
| The PHP thread meanwhile | serves other requests | runs nothing else |
| For | a query, a call to a service, a file, a long computation | a computation of microseconds on what is in memory |

`In` is any type that serde can read (`Deserialize`), and `Out` any type
that serde can write (`Serialize`). `E` is `cairo::Error` or any error of
the standard library or another crate, so `?` works.

A `quick` function must not wait: no socket, no file, no lock that
another thread may hold for long. While it runs, its PHP thread serves
nobody.

## The parameters of the PHP function

The fields of the argument's type are the parameters, by their serde
names and in the struct's order.

| Rust type of a field | PHP type |
|---|---|
| `bool` | `bool` |
| `i8` to `i64`, `u8` to `u64` | `int` |
| `f32`, `f64` | `float` (an int is taken too) |
| `String`, `char` | `string` |
| a struct, a map, a `Vec`, a tuple | `array` (or an object that becomes one) |
| an enum, anything else | `mixed` |
| `Option<T>` | the type of `T`, or null |

- The last fields that are an `Option` may be left out of a call.
- **Null is refused for a field that is no `Option`.** This differs from
  Go, where null leaves the field at its zero value. The same holds for a
  field that a call by `Native::call()` leaves out: serde reports it as
  missing, unless the field has `#[serde(default)]`.
- A number that does not fit the Rust type fails the call with the kind
  `arguments`: `300` for a `u8`, `-1` for a `u32`, `1.5` for an integer.
- A `String` is UTF-8. Other bytes fail the call. For bytes that need not
  be text (a file's contents, a hash), take a type that asks serde for
  bytes, such as `serde_bytes::ByteBuf`: PHP passes and gets a string.
- An argument that is no struct (a map, a `Vec`, a tuple,
  `serde_json::Value`) is one parameter, the array, as with
  `Native::call()`. `()` is a function with no parameter.
- `#[serde(rename = "...")]`, `rename_all` and `skip` work as everywhere.
  A struct with `#[serde(flatten)]`, or a field whose name PHP cannot
  write as a variable, takes the one array.

The result is typed in PHP where its Rust type is a number, a bool or a
string (`float`, `int`, `bool`, `string`, or with `Option` the same or
null). Any other result is `mixed`: a struct or a map comes back as an
array with string keys, a `Vec` as a list, `()` as null. A map is written
with its keys in order. A `u64` result is `mixed` too, because a value
past PHP's largest integer comes back as a float.

A PHP object reaches Rust as the JSON text that `json_encode()` makes of
it, and the crate reads that text into the type you asked for.

## Failures

```rust
fn find(id: i64) -> Result<Order, cairo::Error> {
    let row = db::get(id)?;                      // any error: kind "error"
    row.ok_or_else(|| cairo::Error::new("not_found", "no such order"))
}
```

PHP gets a `Cairo\NativeException` whose `kind` is the one you gave, or
`error` for any other error, with the error's text as the message.

**A panic fails its own call.** PHP gets the kind `internal` with the
name of the function and nothing of the panic. The panic's own message is
in the server's output, where Rust writes it. The server and the other
requests go on.

## The context of a call that waits

```rust
fn check(ctx: &cairo::Context, target: Target) -> Result<Check, cairo::Error> {
    let limit = ctx.remaining().unwrap_or(Duration::from_secs(2));
    // give the connect no more than `limit`
}
```

| Method | What it tells |
|---|---|
| `ctx.deadline()` | when the call must be done, if it has an end |
| `ctx.remaining()` | how long until then, zero once it is past |
| `ctx.done()` | whether the context has ended: nobody waits for the result any more |

The context is the one of the PHP code that called: the request's
deadline, a client that left, `withTimeout()`, `cancel()`. When it ends,
PHP gets the context's exception at once, the request is answered, and
the thread serves on.

**Your function is not stopped.** Rust has no safe way to stop a thread
in the middle of its work. Give everything that waits a timeout from
`remaining()`, and look at `done()` in a long loop. A function that runs
on past the end of its context keeps its place (see below) until it
returns.

**At most 64 calls wait in Rust at one time.** A call that waits holds a
system thread for its length. The 65th call waits for a free place, with
its fiber suspended, and gives up when its own context ends.
`CAIRO_NATIVE_WAITS` in the server's environment sets another number,
from 1 to 4096.

## Rust calls PHP: handlers

Some work starts in Rust and belongs to PHP: a message from a queue, a
timer, a change that Rust watches for. `server.php` declares a handler by
name, as for [Go](native-functions.md#go-calls-php-handlers), and your
Rust code calls it:

```php
use Cairo\Context;

$app->handle('monitor.changed', function (array $change, Context $ctx) use ($alerts): void {
    $alerts->send($change['service'], $change['up']);
});
```

```rust
#[derive(Serialize)]
struct Change<'a> {
    service: &'a str,
    up: bool,
}

/// Runs beside the requests, from the server's start to its stop.
fn watch(ctx: &cairo::Context) -> Result<(), cairo::Error> {
    while !ctx.done() {
        for (service, up) in changes() {
            cairo::call::<_, ()>(ctx, "monitor.changed", &Change { service, up })?;
        }
        pause(ctx, Duration::from_secs(30));
    }
    Ok(())
}

cairo::module! {
    start "monitor.watch" => watch,
}
```

`cairo::call(ctx, name, &input)` passes `input` as the handler's array (a
struct or a map; `&()` is an empty array) and returns what the handler
returned, read into the type you ask for, by the rules of a function's
argument. Both are copies: nothing of PHP's memory is shared with Rust.
Return arrays and scalars from the handler.

**A call runs as a request does.** The handler runs in a fiber of a PHP
thread, so a handler that waits suspends only itself. It gets a `Context`
of its own, which ends when `ctx` ends. The slow request log names a call
`handler:monitor.changed`, and a call counts against `maxInFlight()`.

**`start "name" => function`** in `cairo::module!` registers what lives
beside the requests: `fn(&cairo::Context) -> Result<(), E>`. The server
runs it on a thread of its own once it has started, and its context ends
when the server stops: return then. An error it returns is logged, a
panic too, and the server goes on. PHP gets no function for it, and
`cairo php` starts no server and runs none of them. The name is for the
log.

**A function that waits can call too**, with its own `ctx`:

```rust
fn build(ctx: &cairo::Context, query: Query) -> Result<Report, cairo::Error> {
    let rows: Vec<Row> = cairo::call(ctx, "report.rows", &query)?;
    Ok(report(rows))
}
```

A `quick` function has no context, so it cannot call: it holds its PHP
thread, which the handler would need.

### When a call fails

A failed call is an `Err(cairo::Error)`, whose `kind()` says what
happened:

| Kind | When |
|---|---|
| The handler's own | It threw `new Cairo\NativeException('not_found', 'no such order')` |
| `php` | It threw anything else. The message is the exception's; the server's log has the trace |
| `unknown_handler` | `server.php` declares no handler of that name |
| `result` | What the handler returned does not fit the type you asked for |
| `arguments` | `input` has no form in PHP (a map whose keys are neither strings nor integers, an integer wider than 64 bits) |
| `canceled`, `deadline_exceeded` | `ctx` ended before the answer came |
| `reentrant` | The call could only wait for itself (below) |
| `not_running` | No server runs in this process (`cairo php`) |

With `?` the failure becomes your function's own, kind and message, so
PHP that called your function gets the kind the handler threw.

### Calls that are refused as `reentrant`

The request that called your function waits for it, and the handler needs
a place to run meanwhile. Where there is none the call is refused at
once, because it would wait for itself:

| Called from | Fiber mode | Fiber mode with `maxInFlight()` | Isolated, classic |
|---|---|---|---|
| A `start` function | Runs | Runs | Runs |
| A function that waits, with its `ctx` | Runs | `reentrant` | `reentrant` |

One more case is Rust's own. A function that waits holds one of the 64
places until it returns. A handler that it called may call Go functions
and quick Rust functions, but a Rust function that waits is refused there
as `reentrant`: it would need a second place while the first is held, and
with every place held that way nothing would ever return. The same holds for
code of that handler under `Context::withoutCancel()`, and the tasks it
starts there: they are still the handler's while it runs.

## Routes

**`route "name" => function`** in `cairo::module!` registers an HTTP route
that Rust answers by itself, with no PHP between the client and your code:
a `fn(&cairo::Context, cairo::Request) -> cairo::Response` on the types of
the `http` crate, which `server.php` declares with `new
Cairo\Http\RustRoute('name')`. See [Native routes](native-routes.md#rust-routes).

## Building a binary with your library

The builder makes the binary, as it does for
[Go modules](native-functions.md#building-a-binary-with-your-functions).
The images whose tag ends in `-rust` have Rust in them.

```sh
docker run --rm -v "$PWD:/app" ghcr.io/cairophp/cairo-builder:0.19-php8.6-rust \
  --with-rust /app/rust -o /app/bin/cairo
```

Or as a stage of your app's image:

```dockerfile
FROM ghcr.io/cairophp/cairo-builder:0.19-php8.6-rust AS build
COPY rust/ /app/rust/
RUN cairo-build --with-rust /app/rust -o /out/cairo

FROM ghcr.io/cairophp/cairo:0.19-php8.6
COPY --from=build /out/cairo /usr/local/bin/cairo
COPY --chown=cairo:cairo . /app
```

| Option | What it does |
|--------|--------------|
| `--with-rust /a/directory` | Adds the Rust package in that directory, by its absolute path inside the container. The directory has `Cargo.toml` and `Cargo.lock`. One package for a binary |
| `--with module@version` | Adds a Go module too: Go and Rust functions live in one binary |
| `-o FILE` | Where the binary is written |
| `--strict` | Builds nothing when a crate of your `Cargo.lock`, or a Go module, has a known vulnerability |
| `--mercure` | Links the [Mercure hub](mercure.md) in. A binary of the builder has none otherwise, as for Go modules |

There is an image with Rust for each PHP that a release ships, on musl
(`0.19-php8.6-rust`) and on glibc (`0.19-php8.6-gnu-rust`), for amd64 and
arm64. It has Rust 1.100.

- **Commit your `Cargo.lock`.** The builder builds exactly what it says
  (`cargo build --release --locked`) and refuses a package without one.
  No newer version of a crate comes into a build on its own.
- **Your library is built on the `cairo` crate that your lock file
  names.** Take the tag of the Cairo release that the builder's image
  has. A library built for another release stops the build: the builder
  runs the new binary once, and a binary whose library does not fit says
  so and exits.
- **What it checks.** Before cargo builds, `cargo audit` looks up every
  crate of your `Cargo.lock` among the known vulnerabilities and prints
  what it finds. `--strict` makes a finding, or a check that could not be
  made, the end of the build.
- **cargo runs code while it builds**: the build scripts and the
  procedural macros of the crates you depend on. They run inside the
  container, with what you mounted or copied into it. Depend on crates as
  you would on Composer packages: ones you trust, pinned.
- **cargo builds inside the image**, not in your directory, so the mount
  gets no `target` folder. In a Dockerfile, a
  [cache mount](https://docs.docker.com/build/cache/optimize/#use-cache-mounts)
  on `/work/rust` keeps the compiled crates between builds.
- **A private crate** needs your credentials for its registry or its git
  host in the build. In a Dockerfile, pass them as a
  [build secret](https://docs.docker.com/build/building/secrets/), never
  as a build argument or an `ENV`.
- **A crate that needs a C library** (a `-sys` crate) needs that library
  as a static library in the builder: add it in your stage before
  `cairo-build`. This was not tested with any particular crate.

Without Docker, in a checkout of Cairo's source: `scripts/rust-lib.sh
/your/package /some/directory` builds the library, and a
[native build](building.md) with the build tag `rust` and
`CGO_LDFLAGS=-L/some/directory` links it.

## What a call costs

Measured on one thread of a cloud VM, PHP 8.6, the same function written
in Go and in Rust and called as its own PHP function:

| Call | Go | Rust |
|---|---:|---:|
| Nothing in, nothing out | 122 ns | 40 ns |
| Two ints in, an int out | 95 ns | 32 ns |
| Four floats in, a float out | 113 ns | 55 ns |
| Two points in, a float out | 355 ns | 238 ns |
| An order of nine fields in and out | 2.2 µs | 1.6 µs |

A quick function in Rust is called straight from the PHP thread. One in
Go passes through Go's runtime on the way in and on the way out.

In requests the difference shows where a page makes many calls that
carry arrays. On four threads, 100 calls with the order in a request:
10,700 requests per second with the Go function and 15,400 with the Rust
one. With 10 calls a request, or with 100 calls on numbers alone, the two
were within the noise of the measurement.

**A function that waits costs more in Rust than in Go**: 1.3 µs against
0.8 µs for one that returns at once. The call passes through Go on its
way to your function, and Cairo sets up the flag that `done()` reads.
Next to what such a function waits for, a query or a call to a service,
that is small.

The measurements, with their ranges and how each was made, are in
[cairophp/benchmarks](https://github.com/cairophp/benchmarks/blob/main/IMPROVEMENTS.md),
step 38.

## Security

- **The same list.** Only the functions that `cairo::module!` names can be
  called, by those names.
- **Rust reaches the handlers and nothing else of PHP.** `cairo::call()`
  runs a name that `server.php` gave to `$app->handle()`, as Go's
  `cairo.Call()` does.
- **Arguments are checked before your code runs.** Every length is
  checked against the data, nesting stops at 64 levels (128 inside the
  JSON text of an object), and a value of the wrong type fails the call.
  Ranges and meanings are yours to check.
- **A failure's message repeats no value.** When an argument does not
  fit, the message says what was expected, never what was passed.
- **Error texts reach PHP, not the client.** As for Go: the text of your
  error is the exception's message. Answer clients with your own text.
- **The crate itself has no `unsafe` in the code that reads and writes
  values.** The `unsafe` it has is the boundary to Cairo: the one symbol
  that `cairo::module!` defines and the calls through Cairo's table of
  functions.
- **A function is as trusted as Cairo itself.** It is native code in the
  server's process. Compile in only the crates you would run as the
  server, pin them with `Cargo.lock`, and check them with `cargo audit`,
  which the builder does at every build.
- **Rust's memory safety ends at `unsafe`.** Your own `unsafe` code, a
  dependency's, or a C library behind a `-sys` crate can corrupt the
  server's memory as C can.

## Limits

- One library in a binary, with one `cairo::module!`. A library can
  depend on as many crates as it needs.
- A `quick` function runs on the stack of the PHP fiber that called it.
  Deep recursion belongs in a function that waits.
- What stops the whole server, as in any Rust program: a panic while
  another panic unwinds, running out of memory, a stack overflow, and
  undefined behavior in `unsafe` code.
- Memory that your function takes is not counted against PHP's
  `memory_limit`.
- A handler that a Rust function called cannot call a Rust function that
  waits ([above](#calls-that-are-refused-as-reentrant)).
- `async fn` is not taken. A function that waits holds its thread until
  it returns.
- A static binary has 128 thread keys for the whole process, which is
  the limit of its C library (musl). From PHP 8.5 on, each PHP thread
  takes three of them for an OpenSSL context of its own, so about 38 PHP
  threads use them up, and the threads after that share OpenSSL's default
  context, as every thread does on PHP 8.4. Rust's standard library needs
  one key, which the crate takes as your library starts. A C library that
  your crate wraps and that makes a thread key of its own
  (`pthread_key_create`) can find none left with that many PHP threads.
  The glibc binaries (`-gnu`) have 1,024 keys.
