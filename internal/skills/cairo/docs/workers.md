# Commands and queue workers

`cairo run` runs more than servers: scripts, migrations, `artisan`,
`bin/console` and Composer run with the PHP inside the binary. You will run a
few commands, then write a queue worker on PostgreSQL that works on four jobs
at once in one process and stops cleanly when it is told to.

**You need:** Cairo ([Your first app](first-app.md) installs it) and the
PostgreSQL database of [A REST API on PostgreSQL](rest-api.md), with the
same `DB_DSN`, `DB_USER` and `DB_PASSWORD` in the environment.

## 1. The binary as `php`

```sh
cairo run -v
cairo run -r 'echo PHP_VERSION, "\n";'
cairo run -d memory_limit=512M script.php
cairo run artisan migrate --force          # a Laravel app
cairo run bin/console cache:clear          # a Symfony app
cairo run composer.phar install --no-dev   # Composer, from its phar
```

A script runs as it does under `php`: `PHP_SAPI` is `cli`, `$argv` is
there, the exit status is the script's. On a machine or an image with no
other PHP, make the name `php` point at the binary, and tools that call
`php` find it:

```sh
ln -s /usr/local/bin/cairo /usr/local/bin/php
php artisan queue:work
```

The official image does this already.

## 2. A queue in a table

```php
<?php // queue.php
/** Creates the jobs table, then queues $argv[1] jobs (10 by default). */
$pdo = new PDO(getenv('DB_DSN'), getenv('DB_USER'), getenv('DB_PASSWORD'));
$pdo->exec(<<<'SQL'
    CREATE TABLE IF NOT EXISTS jobs (
        id          bigserial PRIMARY KEY,
        payload     jsonb NOT NULL,
        status      text NOT NULL DEFAULT 'queued',
        finished_at timestamptz
    )
    SQL);
$add = $pdo->prepare('INSERT INTO jobs (payload) VALUES (?)');
$count = (int) ($argv[1] ?? 10);
for ($i = 1; $i <= $count; $i++) {
    $add->execute([json_encode(['email' => "user$i@example.com"])]);
}
echo "queued $count jobs\n";
```

```sh
cairo run queue.php 20
```

## 3. A worker that runs four jobs at once

Each job here "sends an email", which is half a second of waiting on
another server. One job at a time, twenty take ten seconds. With four tasks
that each take a job, one process works on four at once, and their waits
overlap:

```php
<?php // worker.php
use Cairo\{Channel, Signal};
use Cairo\Sync\WaitGroup;

const LOOPS = 4;

/** Takes the next queued job, or null. SKIP LOCKED lets many loops and workers share the table. */
function claim(PDO $pdo): ?array
{
    $row = $pdo->query(<<<'SQL'
        UPDATE jobs SET status = 'running'
        WHERE id = (SELECT id FROM jobs WHERE status = 'queued' ORDER BY id
                    FOR UPDATE SKIP LOCKED LIMIT 1)
        RETURNING id, payload
        SQL)->fetch(PDO::FETCH_ASSOC);
    return $row === false ? null : ['id' => $row['id'], 'payload' => json_decode($row['payload'], true)];
}

function sendEmail(array $payload): void
{
    usleep(500_000);                 // stands in for the mail server's answer
}

// SIGTERM (docker stop, systemd, Kubernetes) and Ctrl-C ask the worker to stop.
$stop = new Channel(1);
Signal::notify($stop, Signal::TERM, Signal::INT);

$running = true;
$loops = new WaitGroup();
for ($n = 1; $n <= LOOPS; $n++) {
    $loops->go(function () use (&$running, $n): void {
        $pdo = new PDO(getenv('DB_DSN'), getenv('DB_USER'), getenv('DB_PASSWORD'));   // a connection per loop
        while ($running) {
            $job = claim($pdo);
            if ($job === null) {
                Cairo\sleep(1);      // nothing queued: look again in a second
                continue;
            }
            sendEmail($job['payload']);
            $pdo->prepare("UPDATE jobs SET status = 'done', finished_at = now() WHERE id = ?")
                ->execute([$job['id']]);
            echo "loop $n: job {$job['id']} done\n";
        }
    });
}

$stop->recv();                       // waits here until a signal arrives
echo "stopping after the jobs in hand\n";
$running = false;
$loops->wait();
echo "stopped\n";
```

```sh
cairo run queue.php 20
time cairo run worker.php            # press Ctrl-C once the queue is empty
```

```
loop 1: job 1 done
loop 2: job 2 done
loop 3: job 3 done
loop 4: job 4 done
...
loop 4: job 20 done
^Cstopping after the jobs in hand
stopped
```

The twenty jobs are done in about two and a half seconds, five rounds of
four. What makes it work:

- **One connection per loop.** A PDO connection runs one query at a time,
  so each loop opens its own, as each request does from a pool in a server.
- **Waits suspend one loop.** `usleep()`, the queries and `Cairo\sleep()`
  suspend the fiber that calls them; the others run meanwhile. The same
  holds for curl, sockets and PHP's streams, so a real `sendEmail()` with
  an SMTP or HTTP client behaves the same way.
- **The signal arrives on a channel.** `Signal::notify()` sends it there, as
  in Go, and the main script, which waits for it, does the stopping: the loops
  finish the job in hand and end ([Stop it
  yourself](programs.md#stop-it-yourself)).
- **`FOR UPDATE SKIP LOCKED`** lets the loops, and several worker
  processes, take jobs from one table without taking the same one twice.

`LOOPS` is the knob: more loops for jobs that mostly wait, fewer for jobs
that mostly compute, where one process per core does better.

## 4. Running it for real

A worker is a long-running process; let your supervisor start and restart
it, and stop it with `SIGTERM`:

```ini
# /etc/systemd/system/mail-worker.service
[Service]
ExecStart=/usr/local/bin/cairo run /srv/app/worker.php
EnvironmentFile=/srv/app/worker.env
Restart=always
KillSignal=SIGTERM
TimeoutStopSec=30
```

In Docker, a worker is the same image as the server with another command:

```sh
docker run -d --env-file worker.env my-app run worker.php
```

Framework workers need nothing of this guide: `cairo run artisan
queue:work` and `cairo run bin/console messenger:consume` run, finish the
job in hand on `SIGTERM`, and end, as they do under PHP.

## Where to go next

- The details: [PHP command line](cli.md) (options, signals, programs
  with an event loop of their own, `CAIRO_PHP_CLI`),
  [Concurrency API](concurrency.md).
- Laravel's workers in the image: [Docker](docker.md#laravel-in-the-image).
