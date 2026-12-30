<?php
/**
 * PHP's superglobals for an HTTP request: every handler has them, and the
 * framework adapters build their requests from the same values.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    /** Gives a request PHP's superglobals. */
    final class Superglobals
    {
        /** @var ?array<string, mixed> what the app put in $_SERVER as its thread started */
        private static ?array $thread = null;
        /** @var ?array<string, mixed> fiber mode: all that $_SERVER had as the thread started, the process's environment too */
        private static ?array $before = null;
        /**
         * The request fill() last built for, by event id, and its build: a
         * framework adapter that builds its request from the same values
         * (Symfony, Laravel, PSR-7) takes them instead of building them a
         * second time. An isolated thread runs one request at a time.
         * @var ?array{int, array{get: array, post: array, cookies: array, server: array, files: array}}
         */
        private static ?array $filled = null;

        /**
         * What PHP has in $_SERVER for a script of the command line: a
         * program's own (cairo run), which none of its requests has.
         */
        private const COMMAND_LINE = [
            'argv', 'argc', 'PHP_SELF', 'SCRIPT_NAME', 'SCRIPT_FILENAME', 'PATH_TRANSLATED', 'DOCUMENT_ROOT', 'REQUEST_TIME', 'REQUEST_TIME_FLOAT',
        ];

        /** Isolated and classic mode: the thread runs one request at a time, and they are its own. */
        public static function fill(array $event): void
        {
            $thread = self::$thread ??= self::ofThread();
            [$_GET, $_POST, $_COOKIE, $_SERVER, $_FILES, $_REQUEST] = self::of($event);
            $_SERVER += $thread;
            \cairo_input_for_filter($_GET, $_POST, $_COOKIE, $_SERVER);   // for filter_input()
            \cairo_http_body((string) ($event['body'] ?? ''));              // for php://input
        }

        /**
         * Fiber mode: the running request has superglobals, headers and a
         * page of its own from here on, which change places with those of
         * the thread's other requests (fiber_request.c). Before requests had
         * one, $_SERVER was the thread's here, with the process's
         * environment in it, and apps read their settings there: it stays,
         * under the request's own keys. No HTTP_ name does: in a request
         * that is a header of its client.
         */
        public static function begin(array $event): void
        {
            self::$before ??= array_filter(
                $_SERVER,
                self::ofTheApp(...),
                ARRAY_FILTER_USE_KEY,
            );
            $of = self::of($event);
            $of[3] = array_replace(self::$before, $of[3]);
            \cairo_request_begin((string) ($event['body'] ?? ''), ...$of);
        }

        /** @return array{array, array, array, array, array, array} $_GET, $_POST, $_COOKIE, $_SERVER (the request's own keys), $_FILES and $_REQUEST */
        private static function of(array $event): array
        {
            $g = self::build($event);
            self::$filled = [(int) $event['id'], $g];
            // PHP reads a form for POST alone. The adapters take a body's
            // fields for the other methods too, as the frameworks do.
            $post = $event['method'] === 'POST' ? $g['post'] : [];
            return [$g['get'], $post, $g['cookies'], $g['server'], $g['files'], array_merge($g['get'], $post)];
        }

        /**
         * Isolated and classic mode: what the app put in $_SERVER as its
         * thread started: Symfony's runtime and Dotenv put the app's settings
         * there, and read them there. The process's own environment is left
         * out: getenv() has it, and copying it into every request measured
         * 2.6% of a real request.
         * A classic request does this each time (its statics die with it),
         * and each getenv() takes the process's environment lock: while
         * $_SERVER holds the environment, one getenv() for all keys is
         * cheaper; without it (a classic thread's later requests), one per
         * key.
         * @return array<string, mixed>
         */
        private static function ofThread(): array
        {
            $env = \count($_SERVER) > 32 ? getenv() : null;
            return array_filter(
                $_SERVER,
                static fn (mixed $value, int|string $key): bool => self::ofTheApp($key)
                    && ($env === null ? getenv($key) : $env[$key] ?? false) !== $value,
                ARRAY_FILTER_USE_BOTH,
            );
        }

        /** Whether a request may have this key of $_SERVER from its thread: not a header's name, and not the command line's. */
        private static function ofTheApp(int|string $key): bool
        {
            return is_string($key) && !str_starts_with($key, 'HTTP_') && !\in_array($key, self::COMMAND_LINE, true);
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
            $get = [];
            if (($event['query'] ?? '') !== '') {
                parse_str((string) $event['query'], $get);
            }
            $server = \cairo_server_vars($event);
            if (isset($server['HTTP_AUTHORIZATION'])) {
                $server += self::authorization($server['HTTP_AUTHORIZATION']);
            }
            return [
                'get' => $get,
                'post' => Form::fields($event),
                'cookies' => isset($server['HTTP_COOKIE']) ? \cairo_cookies($server['HTTP_COOKIE']) : [],   // by PHP's own rules
                'server' => $server,
                'files' => ($event['files'] ?? []) === [] ? [] : Form::superglobal($event['files']),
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
