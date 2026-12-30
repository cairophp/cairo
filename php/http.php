<?php
/**
 * The HTTP server on the PHP side: Cairo\Http\Server declares it, and a
 * handler gets a Request (http_request.php) and returns a Response.
 */

declare(strict_types=1);

namespace Cairo\Http {

    use Cairo\App;

    #[\Cairo\Internal\Copied]
    final class Server
    {
        use \Cairo\Configured;

        private readonly App $app;
        private readonly string $listen;

        /**
         * Listens and serves: returns once the server has stopped, its last
         * requests answered. For a program that `cairo run` runs: in the file
         * itself, or in a task beside others (`go(fn () => $server->serve())`).
         * The first serve() of the file starts the threads that answer, so
         * every server is made before it, with its routes or services.
         */
        public function serve(): void
        {
            \Cairo\Internal\Main::serve('http', $this);
        }

        /**
         * Stops the server: it takes no more connections, answers the
         * requests that it has, for as long as `--grace` allows, and then
         * its serve() returns. Returns at that moment too, or sooner under
         * `$ctx->withTimeout()`, which ends the wait and not the stop. For
         * the program and its tasks, as serve() is.
         */
        public function shutdown(): void
        {
            \Cairo\Internal\Main::shutdown('http', $this);
        }

        /** What cairo.yml may set of an HTTP server (config.File.Declaration in Go). */
        private const CONFIGURABLE = ['publicDir', 'static', 'compress', 'maxBodies', 'timeouts', 'metrics', 'health', 'tls', 'autoTls', 'redirectHttp'];

        /** @var list<array{id:int,method:string,path:string,go?:string,rust?:string,cache?:array{ttl:float,stale_while_revalidate:float,vary:list<string>,tags:list<string>}}> */
        private array $routes = [];
        /** @var list<array{prefix:string,dir:string}> */
        private array $static = [];
        private string $publicDir = '';
        private string $scripts = '';
        private string $scriptsFront = 'index.php';
        /** @var list<array{dir:string,prefix:string}> */
        private array $sendfile = [];
        private string $metrics = '';
        private string $live = '';
        private string $ready = '';
        private int $maxBodies = 0;
        private float $readTimeout = 0;
        private float $writeTimeout = 0;
        private float $headerTimeout = 10;
        private float $idleTimeout = 120;
        /** @var list<\Cairo\Middleware> */
        private array $middleware = [];
        /** @var ?array<string, mixed> */
        private ?array $tls = null;
        private bool $h2c = false;
        private string $redirectHttp = '';
        /** @var ?array<string, mixed> */
        private ?array $compress = null;

        /**
         * A server of a program (`cairo run`) that listens on $listen, such
         * as ':8080', or with no $listen on the address of cairo.yml's first
         * HTTP server. serve() starts it.
         *
         * @param ?App $app @internal the App that makes it
         * @param list<array{0: string, 1: list<mixed>, 2: string}> $calls @internal what cairo.yml sets of this server
         */
        public function __construct(?string $listen = null, ?App $app = null, array $calls = [])
        {
            if ($app === null) {
                [$app, $listen, $calls] = \Cairo\Internal\Main::server('http', $this, $listen);
            }
            $this->app = $app;
            $this->listen = $listen;
            $this->configure($calls);
        }

        public function get(string $path, callable|array|GoRoute|RustRoute $handler): static
        {
            return $this->route('GET', $path, $handler);
        }

        public function post(string $path, callable|array|GoRoute|RustRoute $handler): static
        {
            return $this->route('POST', $path, $handler);
        }

        public function put(string $path, callable|array|GoRoute|RustRoute $handler): static
        {
            return $this->route('PUT', $path, $handler);
        }

        public function patch(string $path, callable|array|GoRoute|RustRoute $handler): static
        {
            return $this->route('PATCH', $path, $handler);
        }

        public function delete(string $path, callable|array|GoRoute|RustRoute $handler): static
        {
            return $this->route('DELETE', $path, $handler);
        }

        /**
         * @param callable|array{0:class-string,1:string}|GoRoute|RustRoute $handler a callable,
         *        [Controller::class, 'method'] (the controller is created once per thread),
         *        or a handler compiled into the binary, named with its language
         */
        public function route(string $method, string $path, callable|array|object $handler): static
        {
            if ($handler instanceof GoRoute || $handler instanceof RustRoute) {
                $lang = $handler instanceof GoRoute ? 'go' : 'rust';
                $this->routes[] = ['id' => 0, 'method' => strtoupper($method), 'path' => $path, $lang => $handler->name];
                return $this;
            }
            $id = $this->app->register($handler, strtoupper($method) . ' ' . $path);
            $this->routes[] = ['id' => $id, 'method' => strtoupper($method), 'path' => $path];
            return $this;
        }

        /**
         * Let Go answer repeated GET requests to the route declared just
         * before this call, without running PHP.
         *
         * A response stays fresh for $ttl seconds. After that, for
         * $staleWhileRevalidate more seconds, Go keeps serving it and rebuilds
         * it with one request in the background. Identical requests that
         * arrive while PHP builds a response wait for that one.
         *
         * The key is the route, host, path, raw query string and the $vary
         * request headers. Only 200 responses are stored, and never one with
         * Set-Cookie or Cache-Control private, no-store or no-cache. A request
         * with Authorization or Cookie skips the cache unless $vary names
         * that header.
         *
         * $tags name the route's responses for Cairo\Cache::purge(), which
         * drops them when the data behind them changes.
         *
         * @param list<string> $vary request headers that change the response
         * @param list<string> $tags names to purge the route's responses by
         */
        public function cache(float $ttl, float $staleWhileRevalidate = 0, array $vary = [], array $tags = []): static
        {
            $last = array_key_last($this->routes);
            if ($last === null) {
                throw new \LogicException('cache() applies to the route declared before it: declare a route first');
            }
            $this->routes[$last]['cache'] = [
                'ttl' => $ttl,
                'stale_while_revalidate' => $staleWhileRevalidate,
                'vary' => array_values($vary),
                'tags' => array_values($tags),
            ];
            return $this;
        }

        /**
         * Middleware::timeout() does not apply to the route declared just
         * before this call: for an answer that lasts as long as its client
         * stays, as Response::events() does, or a long download.
         */
        public function noTimeout(): static
        {
            $last = array_key_last($this->routes);
            if ($last === null) {
                throw new \LogicException('noTimeout() applies to the route declared before it: declare a route first');
            }
            $this->routes[$last]['no_timeout'] = true;
            return $this;
        }

        /**
         * The handler of the route declared just before this call reads
         * the request's body in pieces, with Request::read(), while the
         * client sends it: an upload that is larger than memory, or a client
         * that goes on speaking while it is answered. body() is empty then,
         * a form is not parsed, and neither php.ini's post_max_size nor
         * the server's read timeout applies: the handler says when it has
         * read enough.
         */
        public function streamBody(): static
        {
            $last = array_key_last($this->routes);
            if ($last === null) {
                throw new \LogicException('streamBody() applies to the route declared before it: declare a route first');
            }
            $this->routes[$last]['stream_body'] = true;
            return $this;
        }

        /**
         * Handle every request no other route or static path matches, with
         * any method: a Cairo handler, a PSR-15 RequestHandlerInterface, a
         * Symfony HttpKernelInterface or a Laravel HTTP Kernel (see
         * Cairo\Http\Adapter). This is how a whole framework app runs on Cairo.
         * A "GET /" route also matches every GET path, so leave it out then.
         */
        public function fallback(callable|array|object $handler): static
        {
            return $this->route('*', '/', $handler);
        }

        /**
         * Serve the files under $dir at $prefix. Go serves them; no PHP
         * runs. The rules are publicDir()'s: PHP sources and hidden files
         * are never served, and paths cannot leave $dir, symlinks included.
         * A directory is served by its index.html, never listed.
         */
        public function static(string $prefix, string $dir): static
        {
            $this->static[] = ['prefix' => $prefix, 'dir' => $dir];
            return $this;
        }

        /**
         * Serve the files under $dir at their own paths, as a web server's
         * document root does (Laravel's public/), and hand every other request
         * to the routes. Go serves the files; no PHP runs. PHP sources and
         * hidden files (.env, .git) are never served, but for a top-level
         * .well-known (security.txt, ACME challenges), and paths cannot
         * leave $dir, symlinks included.
         */
        public function publicDir(string $dir): static
        {
            $this->own(__FUNCTION__);
            if (!is_dir($dir)) {
                throw new \InvalidArgumentException("publicDir: {$dir} is not a directory");
            }
            $this->publicDir = $dir;
            return $this;
        }

        /**
         * Serve the PHP scripts under $dir as a web server in front of
         * PHP-FPM does, for apps that are a set of scripts (WordPress):
         * /a/b.php runs b.php, /x.php/more runs x.php with PATH_INFO /more,
         * a directory runs its index.php, and a path that names nothing runs
         * $front, the front controller ($dir/index.php by default). The other files under $dir
         * are served by Go, as publicDir() serves them; the source of a
         * script never is, nor hidden files. The script sees the
         * superglobals, php://input, echo and header() as under PHP-FPM.
         *
         * In classic mode each request is a PHP request of its own and has
         * a thread until it ends. In fiber mode many scripts run at once on
         * a thread, each with globals, functions, classes and settings of
         * its own, and one that waits lets the others run. Not in isolated
         * mode.
         */
        public function scripts(string $dir, string $front = 'index.php'): static
        {
            if ($front !== basename($front) || strcasecmp(pathinfo($front, PATHINFO_EXTENSION), 'php') !== 0) {
                throw new \InvalidArgumentException("scripts(): the front controller must be a .php file in \$dir, by its name");
            }
            $this->publicDir($dir);
            $this->scripts = $dir;
            $this->scriptsFront = $front;
            $this->route('*', '/', static fn (Request $req) => \Cairo\Internal\Scripts::run($req));
            $this->routes[array_key_last($this->routes)]['scripts'] = true;
            return $this;
        }

        /** @internal Every route of this server runs the script Go names (scripts()). */
        public function scriptsOnly(): bool
        {
            foreach ($this->routes as $route) {
                if (empty($route['scripts'])) {
                    return false;
                }
            }
            return $this->routes !== [];
        }

        /**
         * Let an answer name a file under $dir, which Go then sends in its
         * place: Response::file(), or the header X-Sendfile with the file's
         * path, as code written for Apache sets it. Symfony's and Laravel's
         * file responses do after BinaryFileResponse::trustXSendfileTypeHeader().
         * With $prefix, the header X-Accel-Redirect and a URL path under it
         * name the file too, as code written for nginx has it. Go sends
         * the file with ranges and If-Modified-Since while the PHP thread
         * goes on; a path cannot leave $dir, symlinks included.
         */
        public function sendfile(string $dir, string $prefix = ''): static
        {
            if (!is_dir($dir)) {
                throw new \InvalidArgumentException("sendfile: {$dir} is not a directory");
            }
            $this->sendfile[] = ['dir' => $dir, 'prefix' => $prefix];
            return $this;
        }

        /**
         * Compress the answers for the clients that accept it
         * (Accept-Encoding). Go does it, for everything this server
         * answers: the routes, the files of static(), publicDir() and
         * sendfile(), and a stream piece by piece, each flush() ending one.
         *
         * $encodings are what an answer made for one request may be encoded
         * with, in the server's order of preference: 'zstd', 'gzip', 'br'.
         * Empty is zstd, then gzip, and Brotli where an answer is compressed
         * once and sent many times (a route with cache()): Brotli makes the
         * smallest answer and costs several times the CPU of the other two.
         * A body shorter than $minBytes leaves as it is: it fits one packet
         * already, and compressing costs CPU whatever the size. So does a
         * body whose Content-Type is not in $types: media types, with one *
         * for any run of characters ('text/*', 'application/*+json'). Empty
         * is the text-like types (HTML, CSS, JavaScript, JSON, XML, SVG,
         * fonts); a list replaces them.
         * $levels by encoding: zstd 1 to 22 (1), br 0 to 11 (5), gzip 1 to 9
         * (1). The fastest levels are the default for what is compressed at
         * every request: a higher one costs much more CPU for a few percent.
         *
         * Never compressed: server-sent events, a part of a body (a Range
         * request), an answer with a Content-Encoding of its own, and one
         * with `Cache-Control: no-transform`. Send that header with a page
         * that holds a secret next to text its client chose: the size of a
         * compressed answer tells about both (BREACH). $skipPrivate does it
         * for every such page at once: an answer with `Cache-Control:
         * private` or `no-store` to a request that has a cookie or an
         * Authorization header leaves uncompressed (a signed-in user's pages:
         * more bytes for them, nothing for the public ones).
         *
         * @param list<string> $encodings
         * @param list<string> $types
         * @param array<string, int> $levels
         */
        public function compress(array $encodings = [], int $minBytes = 1024, array $types = [], array $levels = [], bool $skipPrivate = false): static
        {
            $this->own(__FUNCTION__);
            $this->compress = ['encodings' => array_values($encodings), 'min_bytes' => $minBytes, 'types' => array_values($types), 'levels' => (object) $levels, 'skip_private' => $skipPrivate];
            return $this;
        }

        /**
         * How many bytes of request bodies the server holds at once for
         * PHP, in memory and as uploaded files: 256 MiB unless this says
         * otherwise. A request that would pass it is answered 503 with
         * Retry-After, so what clients send in parallel cannot grow the
         * process or fill the disk without bound. One request's body is
         * limited by php.ini's post_max_size, and a form by
         * upload_max_filesize, max_file_uploads, max_input_vars,
         * max_multipart_body_parts and file_uploads, as under PHP-FPM; its
         * files are kept under upload_tmp_dir, in a directory that only the
         * server can read.
         */
        public function maxBodies(int $bytes): static
        {
            $this->own(__FUNCTION__);
            if ($bytes <= 0) {
                throw new \InvalidArgumentException('maxBodies: give a number of bytes above 0');
            }
            $this->maxBodies = $bytes;
            return $this;
        }

        /** Add Go-side middleware; see Cairo\Middleware. */
        public function use(\Cairo\Middleware $middleware): static
        {
            $this->middleware[] = $middleware;
            return $this;
        }

        /**
         * Serve the process's metrics at $path in Prometheus' text format,
         * and collect them: every HTTP request by method, route and status
         * with how long it took (cairo_http_request_duration_seconds), the
         * gRPC calls served (cairo_grpc_call_duration_seconds), the PHP
         * threads (cairo_php_*), the Go runtime and the process. Go answers;
         * no PHP runs. Without this call nothing is measured.
         *
         * The numbers describe the whole process, so declare the endpoint
         * on a server that only your monitoring reaches:
         *
         *     $app->http('127.0.0.1:9100')->metrics()->health();
         */
        public function metrics(string $path = '/metrics'): static
        {
            $this->own(__FUNCTION__);
            $this->metrics = $path;
            return $this;
        }

        /**
         * Answer health probes without PHP. GET $live is 200 for as long as
         * the process serves: a liveness probe. GET $ready is 200 once the
         * PHP threads take requests and 503 from the moment the process is
         * told to stop: a readiness probe. `cairo serve --drain 5s` keeps
         * serving for that long after the signal, so a load balancer sees
         * the 503 and stops sending before connections close.
         */
        public function health(string $live = '/healthz', string $ready = '/readyz'): static
        {
            $this->own(__FUNCTION__);
            $this->live = $live;
            $this->ready = $ready;
            return $this;
        }

        /**
         * Time limits of a connection, in seconds (0: none). $read covers
         * a request's head and body, $write the answer. $header bounds how
         * long a client takes to send a request's head and $idle how long a
         * kept-alive connection waits for its next request: they have
         * defaults, so a client that sends nothing cannot hold a connection
         * forever. With no $read, a body still has 60 seconds to arrive,
         * unless its route reads it itself (streamBody()).
         */
        public function timeouts(float $read = 0, float $write = 0, float $header = 10, float $idle = 120): static
        {
            $this->own(__FUNCTION__);
            if (min($read, $write, $header, $idle) < 0) {
                throw new \InvalidArgumentException('timeouts must be 0 (none) or more');
            }
            $this->readTimeout = $read;
            $this->writeTimeout = $write;
            $this->headerTimeout = $header;
            $this->idleTimeout = $idle;
            return $this;
        }

        /**
         * Serve HTTPS with the certificate in $certFile (PEM: the
         * certificate, then its chain) and the private key in $keyFile.
         * Clients that ask for HTTP/2 get it. The files are read again when
         * they change, so a renewed certificate needs no restart.
         */
        public function tls(string $certFile, string $keyFile): static
        {
            $this->own('tls', 'autoTls');
            $this->tls = ['cert' => $certFile, 'key' => $keyFile];
            return $this;
        }

        /**
         * Serve HTTPS with certificates that Let's Encrypt issues and renews
         * for $domains. Calling this accepts the terms of service of the
         * certificate authority.
         *
         * The authority checks each domain by connecting to it, so the
         * domains must point to this server and it must listen on port 443,
         * or have redirectHttp() on port 80. The first request for a domain
         * waits for its certificate. $cacheDir keeps the account key and the
         * certificates between restarts: it must survive them, and nobody
         * else should be able to read it. $email is where the authority
         * writes about problems with a certificate. $directory is the ACME
         * directory of another authority, or of Let's Encrypt's staging
         * service while you try things out.
         *
         * @param list<string> $domains host names, without wildcards
         */
        public function autoTls(array $domains, string $cacheDir, string $email = '', string $directory = ''): static
        {
            $this->own('tls', 'autoTls');
            if ($domains === []) {
                throw new \InvalidArgumentException('autoTls: name at least one domain');
            }
            $this->tls = ['domains' => array_values($domains), 'cache_dir' => $cacheDir, 'email' => $email, 'directory' => $directory];
            return $this;
        }

        /**
         * Also accept HTTP/2 without TLS, from clients that start with it
         * (a load balancer or a proxy set to do so). HTTP/1.1 stays. Not
         * for a server with tls() or autoTls(), which has HTTP/2 already.
         */
        public function h2c(): static
        {
            $this->h2c = true;
            return $this;
        }

        /**
         * Also listen on $listen without TLS and send every request there
         * to the same address on this server (308). For a server with tls()
         * or autoTls().
         */
        public function redirectHttp(string $listen = ':80'): static
        {
            $this->own(__FUNCTION__);
            $this->redirectHttp = $listen;
            return $this;
        }

        /**
         * php.ini's limits on a request's body and form, which Go applies:
         * it reads both before PHP runs.
         * @return array<string, bool|int|string>
         */
        private static function inputs(): array
        {
            $parts = ini_get('max_multipart_body_parts');   // PHP 8.3
            return [
                'post_max_size' => self::bytes('post_max_size'),
                'file_uploads' => (bool) ini_get('file_uploads'),
                'upload_max_filesize' => self::bytes('upload_max_filesize'),
                'max_file_uploads' => (int) ini_get('max_file_uploads'),
                'max_input_vars' => (int) ini_get('max_input_vars'),
                'max_multipart_body_parts' => $parts === false ? -1 : (int) $parts,
                'upload_tmp_dir' => (string) ini_get('upload_tmp_dir'),
            ];
        }

        /** A php.ini size ("8M") in bytes. */
        private static function bytes(string $setting): int
        {
            $value = trim((string) ini_get($setting));
            if (\function_exists('ini_parse_quantity')) {
                return ini_parse_quantity($value);
            }
            $units = ['k' => 1 << 10, 'm' => 1 << 20, 'g' => 1 << 30];   // PHP 8.1
            return (int) $value * ($units[strtolower(substr($value, -1))] ?? 1);
        }

        /** @internal */
        public function spec(): array
        {
            return [
                'listen' => $this->listen,
                'read_timeout' => $this->readTimeout,
                'write_timeout' => $this->writeTimeout,
                'header_timeout' => $this->headerTimeout,
                'idle_timeout' => $this->idleTimeout,
                'routes' => $this->routes,
                'inputs' => self::inputs(),
                'max_bodies' => $this->maxBodies,
                'static' => $this->static,
                'public_dir' => $this->publicDir,
                'scripts' => $this->scripts,
                'scripts_front' => $this->scriptsFront,
                'sendfile' => $this->sendfile,
                'middleware' => array_map(static fn ($m) => $m->spec(), $this->middleware),
                'tls' => $this->tls,
                'h2c' => $this->h2c,
                'redirect_http' => $this->redirectHttp,
                'metrics' => $this->metrics,
                'live' => $this->live,
                'ready' => $this->ready,
                'compress' => $this->compress,
            ];
        }
    }
}
