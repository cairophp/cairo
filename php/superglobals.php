<?php
/**
 * PHP's superglobals for an HTTP request: isolated mode fills them, and
 * the framework adapters build their requests from the same values.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    /** Fills PHP's superglobals for isolated-mode requests. */
    final class Superglobals
    {
        /** @var ?array<string, mixed> what the app put in $_SERVER as its thread started */
        private static ?array $thread = null;
        /**
         * The request fill() last built for, by event id, and its build: a
         * framework adapter that builds its request from the same values
         * (Symfony, Laravel, PSR-7) takes them instead of building them a
         * second time. An isolated thread runs one request at a time.
         * @var ?array{int, array{get: array, post: array, cookies: array, server: array, files: array}}
         */
        private static ?array $filled = null;

        public static function fill(array $event): void
        {
            // Symfony's runtime and Dotenv put the app's settings in $_SERVER
            // as the thread starts, and read them there. The process's own
            // environment is left out: getenv() has it, and copying it into
            // every request measured 2.6% of a real request. A classic
            // request does this each time (its statics die with it), and each
            // getenv() takes the process's environment lock: while $_SERVER
            // holds the environment, one getenv() for all keys is cheaper;
            // without it (a classic thread's later requests), one per key.
            if (self::$thread === null) {
                $env = \count($_SERVER) > 32 ? getenv() : null;
                self::$thread = array_filter(
                    $_SERVER,
                    static fn (mixed $value, int|string $key): bool => is_string($key) && !str_starts_with($key, 'HTTP_')
                        && ($env === null ? getenv($key) : $env[$key] ?? false) !== $value,
                    ARRAY_FILTER_USE_BOTH,
                );
            }
            $g = self::build($event);
            self::$filled = [(int) $event['id'], $g];
            $_GET = $g['get'];
            // PHP reads a form for POST alone. The adapters take a body's
            // fields for the other methods too, as the frameworks do.
            $_POST = $event['method'] === 'POST' ? $g['post'] : [];
            $_COOKIE = $g['cookies'];
            $_SERVER = $g['server'] + self::$thread;
            $_REQUEST = array_merge($g['get'], $_POST);
            $_FILES = $g['files'];
            \cairo_input_for_filter($_GET, $_POST, $_COOKIE, $_SERVER);   // for filter_input()
        }

        /**
         * What the superglobals would hold for this request.
         * @return array{get: array, post: array, cookies: array, server: array, files: array}
         */
        public static function build(array $event): array
        {
            if (self::$filled !== null && self::$filled[0] === (int) ($event['id'] ?? 0)) {
                return self::$filled[1];
            }
            parse_str((string) ($event['query'] ?? ''), $get);
            $server = \cairo_server_vars($event);
            return [
                'get' => $get,
                'post' => Form::fields($event),
                'cookies' => isset($server['HTTP_COOKIE']) ? \cairo_cookies($server['HTTP_COOKIE']) : [],   // by PHP's own rules
                'server' => $server + self::authorization($server['HTTP_AUTHORIZATION'] ?? ''),
                'files' => Form::superglobal($event['files'] ?? []),
            ];
        }

        /**
         * The credentials of an Authorization header, as PHP's own SAPIs
         * give them (php_handle_auth_data()).
         * @return array<string, string>
         */
        private static function authorization(string $header): array
        {
            if (strncasecmp($header, 'Basic ', 6) === 0) {
                $pair = explode(':', (string) base64_decode(substr($header, 6)), 2);
                return count($pair) === 2 ? ['PHP_AUTH_USER' => $pair[0], 'PHP_AUTH_PW' => $pair[1]] : [];
            }
            return strncasecmp($header, 'Digest ', 7) === 0 ? ['PHP_AUTH_DIGEST' => substr($header, 7)] : [];
        }
    }
}
