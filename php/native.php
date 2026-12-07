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
     *
     * Each of them is a PHP function of its own as well, under the
     * namespace `Native`, with the fields of its argument as parameters:
     *
     *     $km = \Native\Geo\distance(from: $a, to: $b);
     *
     * The words of the name before the last are the namespace, each
     * written as PSR-4 has it (`user_profile.get` is
     * `Native\UserProfile\get()`), and the last word is the function.
     * PHP checks such a call as it checks any function's: the number of
     * arguments, their names and, where types are strict, their types.
     * The parameters at the end that the function may do without (a
     * pointer, or `omitempty`, in Go) can be left out. Numbers and bools
     * cross as they are, with nothing packed. `cairo funcs --stubs DIR`
     * writes the functions as stubs for IDEs and static analysers. call()
     * is for a name that the code has as a string, and for an argument
     * that is no struct.
     *
     * call() gives the function $args and returns its result. $args is read
     * into the function's argument type by key, as JSON would be, and the
     * result comes back as PHP values: a struct or a map is an array with
     * string keys, a slice a list, bytes a string. No JSON text is made on
     * the way, so a string may hold any bytes.
     *
     * A function that may wait runs in Go while this fiber is suspended,
     * and the thread serves other requests meanwhile; it ends with the
     * current context (a deadline, a client that left, cancel()), which
     * then throws its own exception here. A quick function runs on this
     * thread, which runs nothing else meanwhile: a call with a few values
     * in and one out takes about a third of a microsecond.
     *
     * It throws a NativeException when the function failed (its `kind`
     * says how), when the arguments do not fit it (`arguments`) and when
     * no function has the name (`unknown`), and the context's
     * Context\ContextException when the context ended while the function
     * ran.
     *
     * @method static mixed call(string $name, array<int|string, mixed> $args = []) Call the native function $name with $args and return its result.
     */
    final class Native extends Internal\NativeCall
    {
        /** @var array<string, string>|null the functions that a fiber waits for, each with its operation */
        private static ?array $waits = null;

        /**
         * call() for a name that is no quick function, which is as far as
         * the parent's call() goes, in C (internal/sapi/native_quick.c): a
         * function that this fiber waits for, or nothing that can be called.
         *
         * @param array<int|string, mixed> $args
         */
        private static function later(string $name, array $args): mixed
        {
            // A thread asks Go once: the table is the same for all of them and never changes.
            self::$waits ??= Go::callNow('native.funcs', []);
            if (isset(self::$waits[$name])) {
                try {
                    return Go::call(self::$waits[$name], $args);
                } catch (Context\ContextException | \LogicException $e) {
                    throw $e;
                } catch (\Exception $e) {
                    throw self::failure($e);
                }
            }
            // A name may come from a request: it is repeated only when it could be a function's.
            $named = preg_match('/^[a-z][a-z0-9_.]{0,63}$/D', $name) === 1 ? " named $name" : ' of that name';
            throw new NativeException('unknown', "this binary has no native function$named");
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
