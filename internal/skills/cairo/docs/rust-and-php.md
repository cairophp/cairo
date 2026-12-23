# Rust and PHP in one app: an uptime monitor

You will build a small uptime monitor. You give it the addresses of your
sites, it checks each one every 10 seconds, and it records when a site goes
down and when it comes back. The app needs both directions between PHP and
Rust:

- **Rust calls PHP.** A loop in Rust runs beside the requests, from the
  server's start to its stop. Every 10 seconds it asks PHP for the list of
  sites, checks them at the same time, and hands the results back to PHP.
- **PHP calls Rust.** A route checks one site right away. Rust does the
  check while the request waits, and the PHP thread serves other requests
  meanwhile.

PHP keeps what it is good at: the routes, the database and the rules (when
a site counts as down). Rust does what PHP cannot do from inside a request:
work that runs on its own schedule, and many checks at the same time.

This is the app of [Go and PHP in one app](go-and-php.md) with its Go code
written in Rust. The PHP files are the same, so the two guides show the
two languages side by side.

**This guide needs Cairo 0.15.** Its code was run with PHP 8.6, Rust 1.97
and PostgreSQL 16 on the code that was released as 0.15.0. The reference is
[Native functions in Rust](native-functions-rust.md).

**You need:** Cairo for the first step ([Your first app](first-app.md)
installs it; step 3 builds the binary that serves the app), Rust 1.85 or
newer, Docker, and a PostgreSQL server:

```sh
docker run -d --name uptime-db -p 5432:5432 \
  -e POSTGRES_USER=app -e POSTGRES_PASSWORD=secret -e POSTGRES_DB=uptime postgres:16
export DB_DSN='pgsql:host=127.0.0.1;port=5432;dbname=uptime' DB_USER=app DB_PASSWORD=secret
```

The finished app:

```
uptime/
├── rust/
│   ├── Cargo.toml
│   ├── Cargo.lock    written by cargo; the build needs it
│   └── src/lib.rs    the Rust code, compiled into the cairo binary
├── src/Sites.php     the SQL
├── migrate.php
└── server.php        the routes, and the handlers Rust calls
```

## 1. The database

Two tables: the sites with the result of their last check, and one row
for each time a site was down.

```php
<?php // migrate.php
$pdo = new PDO(getenv('DB_DSN'), getenv('DB_USER'), getenv('DB_PASSWORD'));
$pdo->exec(<<<'SQL'
    CREATE TABLE IF NOT EXISTS sites (
        id         bigserial PRIMARY KEY,
        url        text NOT NULL UNIQUE,
        up         boolean,              -- null until the first check
        status     int,
        ms         int,
        error      text,
        checked_at timestamptz
    );
    CREATE TABLE IF NOT EXISTS incidents (
        id         bigserial PRIMARY KEY,
        site_id    bigint NOT NULL REFERENCES sites ON DELETE CASCADE,
        error      text NOT NULL,
        started_at timestamptz NOT NULL DEFAULT now(),
        ended_at   timestamptz
    );
    SQL);
echo "the tables are ready\n";
```

```sh
cairo php migrate.php
```

## 2. The Rust code

The Rust code is a library of its own, in the folder `rust`:

```sh
mkdir -p rust/src
```

```toml
# rust/Cargo.toml
[package]
name = "uptime"
version = "0.1.0"
edition = "2021"

[lib]
crate-type = ["staticlib"]

[dependencies]
cairo = { git = "https://github.com/cairophp/cairo", tag = "v0.15.0" }
serde = { version = "1.0", features = ["derive"] }
ureq = "3.6"
```

- **`crate-type = ["staticlib"]`**: the library becomes a part of the
  `cairo` binary.
- **`cairo`** is the crate that a library for Cairo is written with. It
  comes from Cairo's repository, at the tag of the release.
- **`ureq`** is an HTTP client from crates.io. Your library can use any
  crate.

```rust
// rust/src/lib.rs
use std::thread;
use std::time::{Duration, Instant};

use serde::{Deserialize, Serialize};

/// A row of the sites table, as PHP gives it.
#[derive(Deserialize)]
struct Site {
    id: i64,
    url: String,
}

/// What one check found.
#[derive(Serialize)]
struct Outcome {
    id: i64,
    up: bool,
    status: u16, // the HTTP status; 0 when there was no answer
    ms: u64,
    error: String,
}

/// What the PHP handler `sites.save` is given.
#[derive(Serialize)]
struct Round {
    results: Vec<Outcome>,
}

/// How long one check may take.
const LIMIT: Duration = Duration::from_secs(5);

cairo::module! {
    waits "uptime.check" => check_now, // PHP calls Rust
    start "uptime.watch" => watch,     // Rust calls PHP, from the server's start to its stop
}

/// Checks one site while PHP waits for the answer. It is a function that
/// waits: it runs on a thread beside the PHP thread, which serves other
/// requests meanwhile.
fn check_now(ctx: &cairo::Context, site: Site) -> Result<Outcome, cairo::Error> {
    // No longer than the request has left.
    let time = ctx.remaining().map_or(LIMIT, |left| left.min(LIMIT));
    Ok(check(&site, time))
}

/// Checks every site every 10 seconds.
fn watch(ctx: &cairo::Context) -> Result<(), cairo::Error> {
    while !ctx.done() {
        if let Err(e) = check_all(ctx) {
            eprintln!("uptime: {e}");
        }
        pause(ctx, Duration::from_secs(10));
    }
    Ok(()) // the server is stopping
}

/// Asks PHP for the sites, checks them 32 at a time, and gives the results
/// back to PHP, which keeps them in the database.
fn check_all(ctx: &cairo::Context) -> Result<(), cairo::Error> {
    let sites: Vec<Site> = cairo::call(ctx, "sites.all", &())?;

    let mut results = Vec::with_capacity(sites.len());
    for group in sites.chunks(32) {
        thread::scope(|scope| {
            let checks: Vec<_> = group
                .iter()
                .map(|site| scope.spawn(|| check(site, LIMIT)))
                .collect();
            results.extend(checks.into_iter().filter_map(|c| c.join().ok()));
        });
    }

    cairo::call(ctx, "sites.save", &Round { results })
}

/// Asks a site once. A site is up when it answers below 500.
fn check(site: &Site, time: Duration) -> Outcome {
    let start = Instant::now();
    let answer = ureq::get(&site.url)
        .config()
        .timeout_global(Some(time))
        .http_status_as_error(false) // a 503 is an answer, not a failed call
        .build()
        .call();
    let (status, error) = match answer {
        Ok(response) => (response.status().as_u16(), String::new()),
        Err(e) => (0, e.to_string()),
    };
    Outcome {
        id: site.id,
        up: status != 0 && status < 500,
        status,
        ms: start.elapsed().as_millis() as u64,
        error,
    }
}

/// Sleeps for a while, or until the server stops.
fn pause(ctx: &cairo::Context, time: Duration) {
    let until = Instant::now() + time;
    while !ctx.done() && Instant::now() < until {
        thread::sleep(Duration::from_millis(100));
    }
}
```

Two lines in `cairo::module!` connect this file to the app:

- **`waits "uptime.check" => check_now`** makes `check_now` a PHP
  function, `Native\Uptime\check()`. The fields of the `Site` struct are
  its parameters, by their names (`check(id: 1, url: '...')`), and the
  `Outcome` comes back to PHP as an array. A function that `waits` may
  wait (here, for the network): it runs on a thread beside the PHP thread,
  and it gets the request's context, so `ctx.remaining()` says how long
  the request still has.
- **`start "uptime.watch" => watch`** runs `watch` on a thread of its own
  once the server has started. `ctx.done()` turns true when the server
  stops, and `watch` returns then. The name is for the log.

And two more things to know about the code:

- **`cairo::call(ctx, "sites.all", &())`** runs the PHP handler named
  `sites.all` and reads what it returns into the type on the left, a
  `Vec<Site>`. The call runs like a request, in a fiber of a PHP thread.
  `&()` passes no arguments.
- **The checks run on threads of their own, 32 at a time**
  (`thread::scope`), and the calls to PHP stay on the thread of `watch`.
  A `cairo::Context` cannot be handed to another thread: the compiler
  refuses it.

Let cargo check the code. This also writes `rust/Cargo.lock`, which pins
the version of every crate, and which the build in the next step needs:

```sh
cd rust && cargo check && cd ..
```

Commit `Cargo.lock` with your code, and keep `rust/target` out of git.

## 3. A binary with the Rust code in it

The Rust code is compiled into the `cairo` binary, so the app runs a binary
of its own. The builder image whose tag ends in `-rust` makes it:

```sh
docker run --rm -v "$PWD:/app" ghcr.io/cairophp/cairo-builder:0.15-php8.6-rust \
  --with-rust /app/rust -o /app/bin/cairo
export PATH="$PWD/bin:$PATH"
```

### Without Docker: a binary built from source

On a machine with a thread-safe PHP
([Building Cairo](building.md) has `make php`), build it from a checkout
of the release:

```sh
git clone --branch v0.15.0 https://github.com/cairophp/cairo ~/cairo-src
cd ~/cairo-src
scripts/rust-lib.sh "$OLDPWD/rust" "$PWD/rust-out"   # builds the library into rust-out
make build TAGS=deprecated_topic,deprecated_claim,rust \
  CGO_LDFLAGS="-L/opt/php-zts/lib -Wl,-rpath,/opt/php-zts/lib -L$PWD/rust-out"
cd - && export PATH="$HOME/cairo-src/bin:$PATH"
```

This guide was run with the native build. Either way, the binary lists the
function it has:

```sh
cairo funcs
```

```
uptime.check  waits  Site -> Outcome  Native\Uptime\check($id, $url)
```

`uptime.watch` is not in the list: it is no function of PHP's.

## 4. The PHP code

The SQL goes in a class of its own:

```php
<?php // src/Sites.php
declare(strict_types=1);

final class Sites
{
    public function __construct(private readonly Cairo\Pool $db)
    {
    }

    public function add(string $url): int
    {
        return $this->db->with(function (PDO $pdo) use ($url): int {
            $st = $pdo->prepare('INSERT INTO sites (url) VALUES (?)
                                 ON CONFLICT (url) DO UPDATE SET url = EXCLUDED.url RETURNING id');
            $st->execute([$url]);
            return (int) $st->fetchColumn();
        });
    }

    /** @return list<array{id: int, url: string}> */
    public function all(): array
    {
        return $this->db->with(fn (PDO $pdo): array
            => $pdo->query('SELECT id, url FROM sites ORDER BY id')->fetchAll(PDO::FETCH_ASSOC));
    }

    /** @return array{id: int, url: string}|null */
    public function find(int $id): ?array
    {
        return $this->db->with(function (PDO $pdo) use ($id): ?array {
            $st = $pdo->prepare('SELECT id, url FROM sites WHERE id = ?');
            $st->execute([$id]);
            return $st->fetch(PDO::FETCH_ASSOC) ?: null;
        });
    }

    /** @return list<array<string, mixed>> */
    public function report(): array
    {
        return $this->db->with(fn (PDO $pdo): array => $pdo->query(
            'SELECT s.id, s.url, s.up, s.status, s.ms, s.error, s.checked_at,
                    (SELECT count(*) FROM incidents i WHERE i.site_id = s.id) AS incidents
             FROM sites s ORDER BY s.id'
        )->fetchAll(PDO::FETCH_ASSOC));
    }

    /**
     * Saves the results of a round of checks. A site that goes down opens an
     * incident, and one that comes back closes it.
     *
     * @param list<array{id: int, up: bool, status: int, ms: int, error: string}> $results
     */
    public function save(array $results): void
    {
        $this->db->with(function (PDO $pdo) use ($results): void {
            $was = $pdo->prepare('SELECT url, up FROM sites WHERE id = ? FOR UPDATE');
            $update = $pdo->prepare('UPDATE sites SET up = ?, status = ?, ms = ?, error = ?, checked_at = now() WHERE id = ?');
            $open = $pdo->prepare('INSERT INTO incidents (site_id, error) VALUES (?, ?)');
            $close = $pdo->prepare('UPDATE incidents SET ended_at = now() WHERE site_id = ? AND ended_at IS NULL');

            foreach ($results as $r) {
                $pdo->beginTransaction();
                $was->execute([$r['id']]);
                $site = $was->fetch(PDO::FETCH_ASSOC);
                if ($site === false) { // deleted meanwhile
                    $pdo->rollBack();
                    continue;
                }
                $error = $r['error'] !== '' ? $r['error'] : ($r['up'] ? null : "HTTP {$r['status']}");
                $update->execute([$r['up'] ? 'true' : 'false', $r['status'] ?: null, $r['ms'], $error, $r['id']]);
                if ($site['up'] !== false && !$r['up']) {
                    $open->execute([$r['id'], $error]);
                    error_log("DOWN {$site['url']}: $error"); // a real app sends an email or a chat message here
                } elseif ($site['up'] === false && $r['up']) {
                    $close->execute([$r['id']]);
                    error_log("UP again {$site['url']}");
                }
                $pdo->commit();
            }
        });
    }
}
```

`save()` is where the rules are: a site that answers 500 or more, or does
not answer, is down. When it goes down an incident starts, and when it comes
back the incident ends. Each site is saved in a transaction of its own.

The routes, and the two handlers that Rust calls:

```php
<?php // server.php
declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Pool;

use function Native\Uptime\check;

require __DIR__ . '/src/Sites.php';

$app = new App();
$sites = new Sites(new Pool(fn () => new PDO(getenv('DB_DSN'), getenv('DB_USER'), getenv('DB_PASSWORD'), [
    PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION,
]), max: 10));

// Rust calls PHP: the watcher in rust/src/lib.rs asks for the sites, then hands
// back what it found.
$app->handle('sites.all', fn (): array => $sites->all());
$app->handle('sites.save', function (array $args) use ($sites): void {
    $sites->save($args['results']);
});

$http = $app->http(':8080');

$http->post('/sites', function (Request $req) use ($sites): Response {
    $url = json_decode($req->body(), true)['url'] ?? null;
    if (!is_string($url) || !in_array(parse_url($url, PHP_URL_SCHEME), ['http', 'https'], true)) {
        return Response::json(['error' => 'an http or https url is required'], 422);
    }
    return Response::json(['id' => $sites->add($url)], 201);
});

$http->get('/sites', fn (): Response => Response::json($sites->report()));

// PHP calls Rust: check one site now and wait for the answer.
$http->post('/sites/{id}/check', function (Request $req) use ($sites): Response {
    $site = $sites->find((int) $req->param('id'));
    if ($site === null) {
        return Response::json(['error' => 'no such site'], 404);
    }
    return Response::json(check($site['id'], $site['url']));
});

// A page to watch, so the example needs no other server: it is down while
// a file named "down" exists.
$http->get('/health', fn (): Response => file_exists(__DIR__ . '/down')
    ? Response::text("down\n", 503)
    : Response::text("ok\n"));

return $app;
```

- **`$app->handle('sites.all', ...)`** and **`$app->handle('sites.save', ...)`**
  declare what Rust's `cairo::call()` can run. Rust reaches these two
  names and nothing else of the app.
- **`check($site['id'], $site['url'])`** calls the Rust function, by the
  name that `use function Native\Uptime\check` imports. Its two arguments
  fill Rust's `Site`, and PHP checks their types before Rust runs.
  (`Native::call('uptime.check', $site)` is the same call with the
  function's name as a string.)
- **`/health`** is a page for the monitor to watch, so you can try it
  without another server. It is down while a file named `down` exists.

## 5. Run it

```sh
cairo serve server.php
```

In another terminal, add two sites: the app's own `/health`, and an address
where nothing listens:

```sh
curl -s localhost:8080/sites -d '{"url":"http://localhost:8080/health"}'
curl -s localhost:8080/sites -d '{"url":"http://localhost:9/"}'
```

```
{"id":1}
{"id":2}
```

Check them now. PHP calls Rust and waits for the answer:

```sh
curl -s -X POST localhost:8080/sites/1/check
curl -s -X POST localhost:8080/sites/2/check
```

```
{"id":1,"up":true,"status":200,"ms":1,"error":""}
{"id":2,"up":false,"status":0,"ms":0,"error":"io: Connection refused (os error 111)"}
```

Within 10 seconds Rust's loop has checked both and given the results to
PHP. The server's log shows the alert from `save()`:

```
level=INFO msg="DOWN http://localhost:9/: io: Connection refused (os error 111)" source=php thread=0
```

And the database has the results:

```sh
curl -s localhost:8080/sites
```

```json
[{"id":1,"url":"http://localhost:8080/health","up":true,"status":200,"ms":0,"error":null,"checked_at":"2026-12-07 12:55:35.625051+00","incidents":0},{"id":2,"url":"http://localhost:9/","up":false,"status":null,"ms":0,"error":"io: Connection refused (os error 111)","checked_at":"2026-12-07 12:55:35.635255+00","incidents":1}]
```

## 6. A site goes down and comes back

Take `/health` down, wait for a round, and bring it back:

```sh
touch down     # /health answers 503
sleep 11
rm down        # /health answers 200 again
```

The log:

```
level=INFO msg="DOWN http://localhost:8080/health: HTTP 503" source=php thread=0
level=INFO msg="UP again http://localhost:8080/health" source=php thread=0
```

And the incident, with its start and its end:

```sh
docker exec uptime-db psql -U app uptime -c 'SELECT site_id, error, started_at, ended_at FROM incidents'
```

```
 site_id |                 error                 |          started_at           |           ended_at
---------+---------------------------------------+-------------------------------+-------------------------------
       2 | io: Connection refused (os error 111) | 2026-12-07 12:55:35.635255+00 |
       1 | HTTP 503                              | 2026-12-07 12:55:45.659633+00 | 2026-12-07 12:55:55.684354+00
(2 rows)
```

## Before you run it for real

- **Do not check addresses inside your network.** The URLs come from
  whoever calls `POST /sites`, and Rust fetches them. Give ureq a resolver
  that refuses private addresses (it sees the addresses after DNS), or let
  only trusted people add sites.
- **A function that waits holds a thread.** 64 of them run at a time
  (`CAIRO_NATIVE_WAITS`), and one more call waits for a place. `watch`
  takes none of these places, and its own threads are bounded by the 32
  of a group.
- **One monitor, not one per replica.** Every process that runs this binary
  runs `watch`. With several replicas, run the loop in one of them (an
  environment variable that `watch` reads), or each site is checked as many
  times.
- **Send the alert.** `error_log()` stands in for an email or a chat
  message: that is PHP code, so it goes in `save()` with the rest of the
  rules.
- **Check the crates.** The builder looks up every crate of `Cargo.lock`
  among the known vulnerabilities before it builds, and with `--strict` it
  builds nothing when it finds one.

## What each crossing costs

Measured on a cloud VM: a call of a function that waits costs 1.3 µs
around the function's own time. A handler call from Rust took 65 µs when
one call followed another, and 0.4 ms when the server had been idle before
it, as it is between two rounds here. Nearly all of that is the wake-up of
sleeping threads (the same calls from Go took 50 µs and 0.3 ms on that
machine). That is why `check_all` makes two calls a round, one for the list
and one for all the results, and not one per site.

The PHP thread is free while Rust waits: on a server with one PHP thread
(`cairo serve --threads 1`), 20 checks at once of a site that answers
after a second took 1.07 seconds together.

[Native functions in Rust](native-functions-rust.md) has the rest:
`quick` functions, which never wait and are called straight from the PHP
thread, which values cross and how, the kinds of failure, and the
builder's options.
