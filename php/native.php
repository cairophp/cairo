<?php

// Cairo\Native: calls to the functions an app compiled into the binary
// (see internal/sapi/native.go). Loaded by runtime.php's autoloader on
// first use.

declare(strict_types=1);

namespace Cairo {

    use Cairo\Internal\Go;

    /**
     * Calls a native function: code in a compiled language that the app
     * built into its cairo binary (Go's `cairo.Func` and `cairo.QuickFunc`).
     *
     *     $km = Native::call('geo.distance', ['from' => $a, 'to' => $b]);
     *
     * Only the functions the binary registered can be called, by the names
     * they were registered under: `cairo funcs` lists them.
     */
    final class Native
    {
        /** @var array<string, string>|null the functions that run on the calling thread, each with its operation */
        private static ?array $quick = null;

        /** @var array<string, string> the functions that a fiber waits for */
        private static array $waits = [];

        /**
         * Call the native function $name with $args and return its result.
         *
         * $args is read into the function's argument type by key, as JSON
         * would be, and the result comes back as PHP values: a struct or a
         * map is an array with string keys, a slice a list, bytes a string.
         * No JSON text is made on the way, so a string may hold any bytes.
         *
         * A function that may wait runs in Go while this fiber is suspended,
         * and the thread serves other requests meanwhile; it ends with the
         * current context (a deadline, a client that left, cancel()), which
         * then throws its own exception here. A quick function runs on this
         * thread, which runs nothing else meanwhile: a call costs about half
         * a microsecond around the function's own time and what its
         * arguments take to cross.
         *
         * @param array<int|string, mixed> $args
         *
         * @throws NativeException the function failed (its `kind` says how), the arguments do not
         *                         fit it (`arguments`), or no function has the name (`unknown`)
         * @throws Context\ContextException the context ended while the function ran
         */
        public static function call(string $name, array $args = []): mixed
        {
            if (self::$quick === null) {
                self::load();
            }
            try {
                if (isset(self::$quick[$name])) {
                    return Go::callNow(self::$quick[$name], $args);
                }
                if (isset(self::$waits[$name])) {
                    return Go::call(self::$waits[$name], $args);
                }
            } catch (Context\ContextException | \LogicException $e) {
                throw $e;
            } catch (\Exception $e) {
                throw self::failure($e);
            }
            // A name may come from a request: it is repeated only when it could be a function's.
            $named = preg_match('/^[a-z][a-z0-9_.]{0,63}$/D', $name) === 1 ? " named $name" : ' of that name';
            throw new NativeException('unknown', "this binary has no native function$named");
        }

        /**
         * Asks Go once for the functions of this binary. A thread asks for
         * itself: the table is the same for all of them and never changes.
         */
        private static function load(): void
        {
            $table = Go::callNow('native.funcs', []);
            self::$waits = $table['waits'];
            self::$quick = $table['quick'];
        }

        /**
         * What a failed call throws. A function's own failure comes as a
         * zero byte, its kind, a zero byte and its message; anything else
         * is the engine's word of a call that did not end (a panic, a
         * result that could not cross).
         */
        private static function failure(\Exception $e): NativeException
        {
            $text = $e->getMessage();
            if ($text !== '' && $text[0] === "\0" && ($end = strpos($text, "\0", 1)) !== false) {
                return new NativeException(substr($text, 1, $end - 1), substr($text, $end + 1));
            }
            return new NativeException('internal', $text, $e);
        }
    }

    /**
     * A call of a native function that failed. `kind` says how: one of
     * Cairo's own kinds, or the one the function gave its error
     * (`cairo.Error{Kind: "not_found"}` in Go).
     *
     * - `unknown`: the binary has no function of that name.
     * - `arguments`: the arguments do not fit the function's.
     * - `error`: the function returned an error that names no kind.
     * - `internal`: the function panicked or its result could not cross;
     *   the server's log has the detail.
     */
    final class NativeException extends \RuntimeException
    {
        public function __construct(public readonly string $kind, string $message, ?\Throwable $previous = null)
        {
            parent::__construct($message, 0, $previous);
        }
    }
}
