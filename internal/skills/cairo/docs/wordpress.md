# WordPress and other PHP scripts

Plenty of PHP is a folder of scripts that a web server runs one by one:
WordPress, an old admin panel, `index.php` and `contact.php`. Cairo serves
them as nginx and PHP-FPM do, in **classic mode**: every request is a fresh
PHP request, with `$_GET`, `$_POST`, sessions, `header()` and `echo`
working as they always have. You will serve a folder with one command,
then put WordPress on Cairo, with a `server.php` that adds a deadline for
every request and an access log, in the same binary.

**You need:** Cairo ([Your first app](first-app.md) installs it). For the
WordPress part, a MySQL or MariaDB server.

## 1. A folder of scripts, no configuration

```php
<?php // site/index.php
session_start();
$_SESSION['visits'] = ($_SESSION['visits'] ?? 0) + 1;
?>
<!doctype html>
<title>Classic PHP</title>
<p>You have been here <?= (int) $_SESSION['visits'] ?> times.</p>
<form method="post" action="/contact.php">
  <input name="email" type="email" required> <button>Subscribe</button>
</form>
```

```php
<?php // site/contact.php
$email = filter_input(INPUT_POST, 'email', FILTER_VALIDATE_EMAIL);
if ($email === null || $email === false) {
    http_response_code(422);
    exit("Please give a valid email address.\n");
}
header('Content-Type: text/plain');
echo 'Subscribed: ', htmlspecialchars($email), "\n";
```

```sh
cairo run site/
```

Open `http://localhost:8080/`: the counter goes up with each visit (the
session works), and the form posts to `contact.php`. Nothing in these files
knows about Cairo. What `cairo run` does with a folder:

- `/` runs `index.php`, `/contact.php` runs that script, and a path with no
  file runs `index.php` (pretty URLs, as WordPress and Laravel want them).
- Other files (CSS, images) are sent by Go; no PHP runs for them.
- PHP code is never sent as a file, nor hidden files (`.env`, `.git/`), nor
  what an editor leaves behind (`config.php.bak`, `index.php~`).
- Each request is PHP's own request: what one script defines is gone for
  the next, as under PHP-FPM.

The command line has the settings that a PHP-FPM pool would:

```sh
cairo run --listen :80 --threads 16 --timeout 30s --php-ini php.ini site/
```

`--threads` is how many requests run at once, like `pm.max_children`, and
`--timeout` is a deadline after which a script stops and the client gets a
504. For an app with a single front controller, give it the folder that the
controller is in: `cairo run public/`.

## 2. WordPress

Download WordPress next to where `server.php` will be:

```sh
curl -fsSL https://wordpress.org/latest.tar.gz | tar xz      # makes wordpress/
cp wordpress/wp-config-sample.php wordpress/wp-config.php
```

Set the database in `wordpress/wp-config.php` (`DB_NAME`, `DB_USER`,
`DB_PASSWORD`, `DB_HOST`) and fill in the keys and salts from
`https://api.wordpress.org/secret-key/1.1/salt/`. Then give PHP the
settings WordPress likes:

```ini
; php.ini
memory_limit = 256M
upload_max_filesize = 64M
post_max_size = 64M
opcache.enable = 1
opcache.memory_consumption = 128
```

`cairo run --php-ini php.ini wordpress/` already serves it. A
`server.php` adds what the command line cannot say:

```php
<?php // server.php
use Cairo\Config;
use Cairo\Http\Server;
use Cairo\Middleware;

Config::concurrency('classic');
Config::threads(16);

$http = new Server(':8080');
$http->use(Middleware::timeout(30))          // a deadline for every request
     ->use(Middleware::accessLog());
$http->scripts(__DIR__ . '/wordpress');      // the folder, served as above

$http->serve();
```

```sh
cairo run --php-ini php.ini server.php
```

Open `http://localhost:8080/` and the installer starts. Everything a site
needs works: the installer, posts, comments, search, feeds, logging in, the
dashboard, pretty permalinks (Settings, Permalinks: no rewrite rules to
write, a path with no file already reaches `index.php`), the REST API,
media uploads and wp-cron.

How many threads: one runs one request at a time, as a PHP-FPM worker
does, so size it as you would `pm.max_children`: enough for the requests
that wait on the database at once, and not so many that MySQL runs out of
connections.

## 3. Faster pages

**Persistent database connections**, for scripts of your own. Each request
opens a new connection, as under PHP-FPM. A persistent one
(`PDO::ATTR_PERSISTENT`) stays with its thread from one request to the
next, which saves a connect per request: about 20% more requests a second
on a page with two queries. End transactions in the script, since the next
request on the thread gets the connection as it was left.

**Opcache.** It is on in the official image; with your own `php.ini`,
turn it on as above. Every request loads WordPress's files again, and
opcache is what makes that cheap.

**Concurrent work inside a script.** Cairo's concurrency functions are
there in every script, with nothing to install. A plugin or a page that
calls three APIs can call them at once:

```php
use function Cairo\{all, async, await};

[$weather, $news] = await(all([
    async(fn () => wp_remote_get('https://api.example.com/weather')),
    async(fn () => wp_remote_get('https://api.example.com/news')),
]));
```

The waits of the two calls overlap. The rest of the script runs as it
always did.

## 4. In production

- **HTTPS**: put the certificate in the declaration
  (`$http->autoTls(['example.com'], '/var/lib/cairo/certs')`), or end TLS in
  a proxy and set `WP_HOME` and `WP_SITEURL` in `wp-config.php`. See
  [Ship it](production.md).
- **Uploads** go to `wp-content/uploads`, which the server's user must be
  able to write; the files are then served by Go.
- **Updates and plugins**: WordPress writes PHP files when it updates
  itself. With opcache's `validate_timestamps` on (PHP's default), the new
  files are used within `opcache.revalidate_freq` (2 seconds). With it off,
  send the [reload signal](reload.md) after each change.

## Where to go next

- The details of classic mode, what a script gets, and the numbers against
  other servers: [Classic mode](classic.md).
- Laravel and Symfony apps run faster in [isolated mode](choose-a-mode.md)
  than in classic: [Laravel](laravel.md), [Symfony](symfony.md).
