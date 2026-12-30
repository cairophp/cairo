# Frameworks on Cairo

| App | Use | Mode |
|---|---|---|
| Laravel, no Octane API used | `cairophp/laravel` (`cairo:serve`) | fibers, a new world per request on one booted app per thread |
| Laravel that uses Octane's API (`Octane::concurrently()`, `tick()`, tables, Octane cache) or Octane commands | `cairophp/laravel-octane` | isolated (default) or `--mode=fibers` |
| Symfony | `cairophp/symfony-runtime` | fibers (a kernel per request in flight) or isolated |
| Slim, Mezzio, any PSR-15 | `$http->fallback($handler)` in `server.php` | fibers if the app is fiber-safe |
| WordPress, Drupal 7, scripts | `cairo run public/`, or `$http->scripts($dir)` in `server.php` | classic; fibers too from {{version}} ([modes.md](modes.md#whole-scripts-in-fiber-mode)) |

All packages are on Packagist. Pin them; read their README for the release
you install. Laravel packages need PHP 8.2+ and Laravel 11, 12 or 13.

## Laravel and Symfony

Their details are skills of their own, which `cairo skills publish` writes
next to this one when asked: `cairo skills publish --laravel` adds
`cairo-laravel`, `--symfony` adds `cairo-symfony`. Read that skill for
anything about the packages above; if the app is on one of them and the
skill is not there, publish again with the flag.

## PSR-15, Slim, Mezzio

```php
$http->publicDir(__DIR__ . '/public');
$http->fallback($slimApp);              // RequestHandlerInterface; PSR-7 from nyholm/psr7, guzzlehttp/psr7,
                                        // php-http/discovery, laminas-diactoros or slim/psr7
$http->post('/webhooks/{source}', new WebhookHandler());   // PSR-15 on one route
```

Route params become PSR-7 attributes; the request's `Cairo\Context` is the
`cairo.context` attribute. `Cairo\Http\Adapter` converts by hand
(`psr15()`, `symfony()`, `toPsr7()`, `fromPsr7()`, `toSymfony()`,
`fromSymfony()`). A Symfony or Laravel request is made as
`createFromGlobals()` makes it under PHP-FPM (the app's
`Request::setFactory()` counts): a header the client did not send is not
there. Use isolated mode until the app is known fiber-safe.

## WordPress and script apps

```sh
cairo run --threads 16 --timeout 30s wordpress/
```

or a `server.php` with `Config::concurrency('classic')` and `scripts()` (see
[modes.md](modes.md#classic-mode)). `wp-config.php` is never served as a
file. Settings for every script go in `php.ini` or `auto_prepend_file`, not
`server.php`.
