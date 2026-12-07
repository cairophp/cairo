# A REST API on PostgreSQL

You will build a small bookmarks API, `/links`, on PostgreSQL: create, list,
read and delete, with a connection pool, input checks, a transaction and a
deadline for each query. Along the way you will see why each fiber needs a
connection of its own, and how many connections a server opens.

**You need:** Cairo ([Your first app](first-app.md) installs it) and a
PostgreSQL server you can reach. To start one in Docker:

```sh
docker run -d --name links-db -p 5432:5432 \
  -e POSTGRES_USER=app -e POSTGRES_PASSWORD=secret -e POSTGRES_DB=app postgres:16
```

The code reads the connection from the environment, never from a file you
commit:

```sh
export DB_DSN='pgsql:host=127.0.0.1;port=5432;dbname=app' DB_USER=app DB_PASSWORD=secret
```

MySQL and MariaDB work the same way with a `mysql:` DSN; see
[MySQL and MariaDB](mysql.md) for the one setting worth changing there.

## 1. The table

A migration is a PHP script, and the Cairo binary is PHP's command line too,
so it runs with `cairo php`:

```php
<?php // migrate.php
$pdo = new PDO(getenv('DB_DSN'), getenv('DB_USER'), getenv('DB_PASSWORD'));
$pdo->exec(<<<'SQL'
    CREATE TABLE IF NOT EXISTS links (
        id         bigserial PRIMARY KEY,
        url        text NOT NULL UNIQUE,
        title      text NOT NULL,
        created_at timestamptz NOT NULL DEFAULT now()
    )
    SQL);
echo "links is ready\n";
```

```sh
cairo php migrate.php
```

## 2. The queries, in a class of their own

Keep SQL out of the routes. Every query has placeholders: a value from a
request never becomes part of the SQL text.

```php
<?php // src/Links.php
final class Links
{
    public function __construct(private readonly Cairo\Pool $db)
    {
    }

    /** @return list<array{id: int, url: string, title: string, created_at: string}> */
    public function latest(int $limit, int $before): array
    {
        return $this->db->with(function (PDO $pdo) use ($limit, $before): array {
            $st = $pdo->prepare('SELECT id, url, title, created_at FROM links
                                 WHERE id < :before ORDER BY id DESC LIMIT :limit');
            $st->bindValue('before', $before, PDO::PARAM_INT);
            $st->bindValue('limit', $limit, PDO::PARAM_INT);
            $st->execute();
            return $st->fetchAll(PDO::FETCH_ASSOC);
        });
    }

    /** @return array{id: int, url: string, title: string, created_at: string}|null */
    public function find(int $id): ?array
    {
        return $this->db->with(function (PDO $pdo) use ($id): ?array {
            $st = $pdo->prepare('SELECT id, url, title, created_at FROM links WHERE id = ?');
            $st->execute([$id]);
            return $st->fetch(PDO::FETCH_ASSOC) ?: null;
        });
    }

    /** Adds a link, or returns null when the URL is there already. */
    public function add(string $url, string $title): ?int
    {
        return $this->db->with(function (PDO $pdo) use ($url, $title): ?int {
            $st = $pdo->prepare('INSERT INTO links (url, title) VALUES (?, ?)
                                 ON CONFLICT (url) DO NOTHING RETURNING id');
            $st->execute([$url, $title]);
            $id = $st->fetchColumn();
            return $id === false ? null : (int) $id;
        });
    }

    public function delete(int $id): bool
    {
        return $this->db->with(function (PDO $pdo) use ($id): bool {
            $st = $pdo->prepare('DELETE FROM links WHERE id = ?');
            $st->execute([$id]);
            return $st->rowCount() === 1;
        });
    }
}
```

`$this->db->with()` borrows a connection from the pool for the callback and
gives it back afterwards. Why a pool and not one `PDO` for the app: in fiber
mode a thread runs many requests at once, and a connection runs one query at
a time. Two fibers that shared one `PDO` would read each other's answers.
`Cairo\Pool` gives each fiber a connection of its own, and when all are in
use, the next fiber waits for one without holding the thread.

## 3. The routes

```php
<?php // server.php
declare(strict_types=1);

use Cairo\App;
use Cairo\Http\{Request, Response};
use Cairo\Middleware;
use Cairo\Pool;
use Cairo\PoolTimeout;

require __DIR__ . '/src/Links.php';

$app = new App();

// server.php runs on every PHP thread, so each thread builds its own pool.
$db = new Pool(
    fn () => new PDO(getenv('DB_DSN'), getenv('DB_USER'), getenv('DB_PASSWORD'), [
        PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION,
    ]),
    max: 10,               // connections per PHP thread
    acquireTimeout: 2.0,   // seconds to wait for a free one
    maxIdleTime: 300,
);
$links = new Links($db);

$http = $app->http(':8080');
$http->use(Middleware::requestId())
     ->use(Middleware::timeout(5));

$http->get('/links', function (Request $req) use ($links): Response {
    $limit = min(100, max(1, (int) ($req->query('limit') ?? 20)));
    $before = (int) ($req->query('before') ?? PHP_INT_MAX);
    return Response::json($links->latest($limit, $before));
});

$http->get('/links/{id}', function (Request $req) use ($links): Response {
    $link = $links->find((int) $req->param('id'));
    return $link === null ? Response::json(['error' => 'no such link'], 404) : Response::json($link);
});

$http->post('/links', function (Request $req) use ($links): Response {
    try {
        $input = $req->json();
    } catch (JsonException) {
        return Response::json(['error' => 'the body is not JSON'], 400);
    }
    $url = (string) ($input['url'] ?? '');
    $title = trim((string) ($input['title'] ?? ''));
    if (!in_array(parse_url($url, PHP_URL_SCHEME), ['http', 'https'], true) || strlen($url) > 2048) {
        return Response::json(['error' => 'url: an http or https URL'], 422);
    }
    if ($title === '' || strlen($title) > 200) {
        return Response::json(['error' => 'title: 1 to 200 characters'], 422);
    }
    $id = $links->add($url, $title);
    return $id === null
        ? Response::json(['error' => 'that URL is saved already'], 409)
        : Response::json($links->find($id), 201);
});

$http->delete('/links/{id}', fn (Request $req): Response =>
    $links->delete((int) $req->param('id')) ? new Response(204) : Response::json(['error' => 'no such link'], 404));

return $app;
```

```sh
cairo serve server.php
```

```sh
curl -i localhost:8080/links -d '{"url":"https://php.net","title":"PHP"}'          # 201
curl -i localhost:8080/links -d '{"url":"https://php.net","title":"again"}'        # 409
curl -i localhost:8080/links -d '{"url":"javascript:alert(1)","title":"x"}'        # 422
curl localhost:8080/links
curl -i -X DELETE localhost:8080/links/1                                           # 204
```

The list pages with `?before=`: the client sends the last `id` it has and
gets the next page, which stays fast however long the table grows.

## 4. When the pool is empty

A pool of 10 per thread, on a machine with 4 cores, is up to 40
connections to PostgreSQL: **threads times `max`** is what your database
sees, and it has to stay under the server's `max_connections`. When a
thread's ten are all out, the eleventh request waits for one. With
`acquireTimeout: 2.0` it waits two seconds at most and then gets a
`PoolTimeout`, which should be a 503 (the server is busy, try again) and not
a 500. Wrap the routes once:

```php
<?php // src/busy.php
use Cairo\Http\Response;
use Cairo\PoolTimeout;

/** Turns a handler's PoolTimeout into a 503 that tells the client to retry. */
function busy(Closure $handler): Closure
{
    return function (...$args) use ($handler): Response {
        try {
            return $handler(...$args);
        } catch (PoolTimeout) {
            return new Response(503, ['Retry-After' => '1'], "busy, retry\n");
        }
    };
}
```

Require it in `server.php` next to `src/Links.php`, and declare each route
that uses the pool through it:

```php
require __DIR__ . '/src/busy.php';

$http->get('/links', busy(function (Request $req) use ($links): Response {
    // ... as before
}));
```


`$db->stats()` returns `open`, `idle`, `waiting` and `max` for a status
page or a log line.

## 5. Deadlines reach the database

Every request has five seconds (`Middleware::timeout(5)`). When a query is
still running at the deadline, its wait ends with
`Cairo\Context\DeadlineExceeded`, the client gets a 504, and Cairo closes
that connection, because PostgreSQL will still send the answer of the query
that was cut. The pool opens a fresh one for the next request.

A slow part can have a budget of its own. A search that may take one second
at most, after which the page shows what it has:

```php
use Cairo\Context;

$http->get('/search', function (Request $req, Context $ctx) use ($db): Response {
    $q = (string) $req->query('q');
    try {
        $rows = $ctx->withTimeout(1.0)->run(fn () => $db->with(function (PDO $pdo) use ($q): array {
            $st = $pdo->prepare("SELECT id, url, title FROM links WHERE title ILIKE '%' || ? || '%' LIMIT 20");
            $st->execute([$q]);
            return $st->fetchAll(PDO::FETCH_ASSOC);
        }));
    } catch (Context\DeadlineExceeded) {
        $rows = [];
    }
    return Response::json(['results' => $rows]);
});
```

Every handler receives the request and its `Context`; most ignore the
second argument. [Context and deadlines](context.md) has the rest.

## 6. See the waits overlap

Give the server one thread and ask PostgreSQL to sleep a second, fifty
times at once:

```php
$http->get('/sleep', fn (): Response => Response::json($db->with(
    fn (PDO $pdo) => $pdo->query('SELECT pg_sleep(1)')->fetchColumn(),
)));
```

```sh
cairo serve server.php --threads 1
time (seq 10 | xargs -P 10 -I{} curl -s -o /dev/null localhost:8080/sleep)     # about 1 s
time (seq 20 | xargs -P 20 -I{} curl -s -o /dev/null localhost:8080/sleep)     # about 2 s
```

Ten requests take a second: libpq's wait suspends only its fiber. Twenty
take two, because the pool has ten connections: the second ten wait for
the first ten to give theirs back. The pool is what bounds the work, not
the thread.

## What you built, and where to go next

A JSON API with validated input, parameterised SQL, a pool per thread that
bounds what the database sees, a 503 when it is full and deadlines that
reach the queries.

- Do several queries of one request at once:
  [Call several services at once](parallel-calls.md).
- Run it in production: [Ship it](production.md).
- The details: [Connection pools](pools.md), [PostgreSQL](postgresql.md),
  [MySQL and MariaDB](mysql.md), [Context and deadlines](context.md).
