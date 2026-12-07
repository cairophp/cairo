# Go and PHP in one app: an uptime monitor

You will build a small uptime monitor. You give it the addresses of your
sites, it checks each one every 10 seconds, and it records when a site goes
down and when it comes back. The app needs both directions between PHP and Go:

- **Go calls PHP.** A loop in Go runs beside the requests, from the
  server's start to its stop. Every 10 seconds it asks PHP for the list of
  sites, checks them all at once, and hands the results back to PHP.
- **PHP calls Go.** A route checks one site right away. Go does the check
  while the request waits, and the PHP thread serves other requests
  meanwhile.

PHP keeps what it is good at: the routes, the database and the rules (when
a site counts as down). Go does what PHP cannot do from inside a request:
work that runs on its own schedule, and many checks at the same time.

**This guide needs Cairo 0.14.** Its code was run with PHP 8.6 and
PostgreSQL 16 on the code that was released as 0.14.0. The reference is
[Native functions](native-functions.md).

**You need:** Cairo for the first step ([Your first app](first-app.md)
installs it; step 3 builds the binary that serves the app), Go 1.27, Docker,
and a PostgreSQL server:

```sh
docker run -d --name uptime-db -p 5432:5432 \
  -e POSTGRES_USER=app -e POSTGRES_PASSWORD=secret -e POSTGRES_DB=uptime postgres:16
export DB_DSN='pgsql:host=127.0.0.1;port=5432;dbname=uptime' DB_USER=app DB_PASSWORD=secret
```

The finished app:

```
uptime/
├── go/uptime/
│   ├── go.mod
│   └── uptime.go     the Go code, compiled into the cairo binary
├── src/Sites.php     the SQL
├── migrate.php
└── server.php        the routes, and the handlers Go calls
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

## 2. The Go code

```sh
mkdir -p go/uptime && cd go/uptime
go mod init example.com/uptime
```

```go
// go/uptime/uptime.go
package uptime

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/cairophp/cairo"
)

// Site is a row of the sites table, as PHP gives it.
type Site struct {
	ID  int64  `json:"id"`
	URL string `json:"url"`
}

// Result is what one check found.
type Result struct {
	ID     int64  `json:"id"`
	Up     bool   `json:"up"`
	Status int    `json:"status"` // the HTTP status; 0 when there was no answer
	Millis int64  `json:"ms"`
	Error  string `json:"error"`
}

var client = &http.Client{Timeout: 5 * time.Second}

func init() {
	cairo.Func("uptime.check", checkNow) // PHP calls Go
	cairo.OnStart(watch)                 // Go calls PHP, from the server's start to its stop
}

// checkNow checks one site while PHP waits for the answer. It is a Func: it
// runs on a goroutine, and the PHP thread serves other requests meanwhile.
func checkNow(ctx context.Context, site Site) (Result, error) {
	return check(ctx, site), nil
}

// watch checks every site every 10 seconds.
func watch(ctx context.Context) error {
	for {
		if err := checkAll(ctx); err != nil {
			slog.Warn("uptime", "err", err)
		}
		select {
		case <-ctx.Done():
			return nil // the server is stopping
		case <-time.After(10 * time.Second):
		}
	}
}

// checkAll asks PHP for the sites, checks them all at once, and gives the
// results back to PHP, which keeps them in the database.
func checkAll(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()

	var sites []Site
	if err := cairo.Call(ctx, "sites.all", nil, &sites); err != nil {
		return err
	}

	results := make([]Result, len(sites))
	var wg sync.WaitGroup
	for i, site := range sites {
		wg.Go(func() { results[i] = check(ctx, site) })
	}
	wg.Wait()

	return cairo.Call(ctx, "sites.save", map[string]any{"results": results}, nil)
}

// check asks a site once. A site is up when it answers below 500.
func check(ctx context.Context, site Site) Result {
	start := time.Now()
	r := Result{ID: site.ID}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, site.URL, nil)
	if err == nil {
		var resp *http.Response
		if resp, err = client.Do(req); err == nil {
			resp.Body.Close()
			r.Status = resp.StatusCode
			r.Up = resp.StatusCode < 500
		}
	}
	if err != nil {
		r.Error = err.Error()
	}
	r.Millis = time.Since(start).Milliseconds()
	return r
}
```

Three lines in `init()` connect this file to the app:

- **`cairo.Func("uptime.check", checkNow)`** makes `checkNow` a PHP
  function, `Native\Uptime\check()`. The fields of the `Site` struct are
  its parameters, by their `json` tags (`check(id: 1, url: '...')`), and
  the `Result` comes back to PHP as an array. A `Func` may wait (here, for the network): it runs on a
  goroutine, and it gets the request's context, so a check ends when the
  request does.
- **`cairo.OnStart(watch)`** runs `watch` on its own goroutine once the
  server has started. Its context ends when the server stops.
- **`cairo.Call(ctx, "sites.all", nil, &sites)`** runs the PHP handler
  named `sites.all` and reads what it returns into `sites`. The call runs
  like a request, in a fiber of a PHP thread. The context gives the whole
  round 9 seconds.

Add the Cairo package and go back to the app's folder:

```sh
go get github.com/cairophp/cairo@v0.14.0
go mod tidy
cd ../..
```

## 3. A binary with the Go code in it

The Go code is compiled into the `cairo` binary, so the app runs a binary
of its own. The builder image makes it:

```sh
docker run --rm -v "$PWD:/app" ghcr.io/cairophp/cairo-builder:0.14-php8.6 \
  --with /app/go/uptime -o /app/bin/cairo
export PATH="$PWD/bin:$PATH"
```

### Without Docker: a binary built from source

On a machine with a thread-safe PHP
([Building Cairo](building.md) has `make php`), build it from a checkout
of the release:

```sh
git clone --branch v0.14.0 https://github.com/cairophp/cairo ~/cairo-src
cd ~/cairo-src
go run ./scripts/go-modules "$OLDPWD/go/uptime"   # adds the module to this checkout
make build                                        # bin/cairo
cd - && export PATH="$HOME/cairo-src/bin:$PATH"
```

This guide was run with the native build. Either way, the binary lists the
function it has:

```sh
cairo funcs
```

```
uptime.check  waits  uptime.Site -> uptime.Result
```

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

The routes, and the two handlers that Go calls:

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

// Go calls PHP: the watcher in go/uptime asks for the sites, then hands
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

// PHP calls Go: check one site now and wait for the answer.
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
  declare what Go's `cairo.Call()` can run. Go reaches these two names and
  nothing else of the app.
- **`check($site['id'], $site['url'])`** calls the Go function, by the
  name that `use function Native\Uptime\check` imports. Its two arguments
  fill Go's `Site`, and PHP checks their types before Go runs.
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

Check them now. PHP calls Go and waits for the answer:

```sh
curl -s -X POST localhost:8080/sites/1/check
curl -s -X POST localhost:8080/sites/2/check
```

```
{"id":1,"up":true,"status":200,"ms":0,"error":""}
{"id":2,"up":false,"status":0,"ms":0,"error":"Get \"http://localhost:9/\": dial tcp 127.0.0.1:9: connect: connection refused"}
```

Within 10 seconds Go's loop has checked both and given the results to PHP.
The server's log shows the alert from `save()`:

```
level=INFO msg="DOWN http://localhost:9/: Get \"http://localhost:9/\": dial tcp 127.0.0.1:9: connect: connection refused" source=php thread=0
```

And the database has the results:

```sh
curl -s localhost:8080/sites
```

```json
[{"id":1,"url":"http://localhost:8080/health","up":true,"status":200,"ms":0,"error":null,"checked_at":"2026-12-06 19:41:25.589349+00","incidents":0},{"id":2,"url":"http://localhost:9/","up":false,"status":null,"ms":0,"error":"Get \"http://localhost:9/\": dial tcp 127.0.0.1:9: connect: connection refused","checked_at":"2026-12-06 19:41:25.623775+00","incidents":1}]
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
 site_id |                                    error                                     |          started_at           |           ended_at
---------+------------------------------------------------------------------------------+-------------------------------+-------------------------------
       2 | Get "http://localhost:9/": dial tcp 127.0.0.1:9: connect: connection refused | 2026-12-06 19:41:25.623775+00 |
       1 | HTTP 503                                                                     | 2026-12-06 19:41:35.628583+00 | 2026-12-06 19:41:45.636119+00
(2 rows)
```

## Before you run it for real

- **Do not check addresses inside your network.** The URLs come from
  whoever calls `POST /sites`, and Go fetches them. Refuse private
  addresses in the dialer of the `http.Client` (its `Control` function sees
  the address after DNS), or let only trusted people add sites.
- **Bound the checks.** `checkAll` starts one goroutine per site. For
  thousands of sites, check a few hundred at a time.
- **One monitor, not one per replica.** Every process that runs this binary
  runs `watch`. With several replicas, run the loop in one of them (an
  environment variable that `watch` reads), or each site is checked as many
  times.
- **Send the alert.** `error_log()` stands in for an email or a chat
  message: that is PHP code, so it goes in `save()` with the rest of the
  rules.

## What each crossing costs

Measured on one thread of a cloud VM: a `Func` call costs 1.4 to 2.2 µs
around the function's own time, and a handler call that comes alone 50 µs,
nearly all of it the wake-up of a sleeping PHP thread. That is why
`checkAll` makes two calls a round, one for the list and one for all the
results, and not one per site.

[Native functions](native-functions.md) has the rest: `cairo.QuickFunc`
for a function that never waits, which values cross and how, the kinds of
failure, and the builder's options.
