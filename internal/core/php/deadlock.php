<?php
/**
 * What becomes of a request whose tasks all wait for one another, where the
 * thread's loop has found that nothing can wake them (deadlock.c).
 */

declare(strict_types=1);

namespace Cairo\Internal {

    use Cairo\Context;
    use Cairo\Task;

    /** @internal */
    final class Deadlock
    {
        /** How many places the log names. */
        private const PLACES = 10;

        /**
         * Logs where $fibers wait and ends what they wait under: each wait
         * throws Context\Deadlock.
         *
         * @param list<\Fiber> $fibers every one of the request
         * @param list<Context> $contexts what those wait under
         * @param list<Task> $tasks where all of them are in await(): what they wait for
         */
        public static function end(array $fibers, array $contexts, array $tasks): void
        {
            $request = 'a request';
            $places = [];
            foreach ($fibers as $fiber) {
                $trace = (new \ReflectionFiber($fiber))->getTrace();
                $place = self::place($trace);
                $places[$place] = ($places[$place] ?? 0) + 1;
                $request = self::route($trace) ?? $request;
            }
            $shown = [];
            foreach (array_slice($places, 0, self::PLACES) as $place => $count) {
                $shown[] = $place . ($count > 1 ? " ($count tasks)" : '');
            }
            $more = count($places) - count($shown);
            \cairo_log("cairo: deadlock: all tasks of $request are asleep, and nothing can wake them. They wait in "
                . implode(', ', $shown) . ($more > 0 ? " and $more more places" : '')
                . '. Each wait throws Cairo\Context\Deadlock.');
            foreach ($contexts as $context) {
                $context->deadlocked();
            }
            foreach ($tasks as $task) {   // no context ends an await(): each finds its task not done
                foreach ($task->waiters as $waiter) {
                    Scheduler::instance()->ready($waiter);
                }
                $task->waiters = [];
            }
        }

        /**
         * The call of the app's that a fiber waits in, and where it is: the
         * last one that no file of Cairo's makes.
         *
         * @param list<array<string, mixed>> $trace
         */
        private static function place(array $trace): string
        {
            foreach ($trace as $frame) {
                if (isset($frame['file']) && dirname($frame['file']) !== __DIR__) {
                    $class = isset($frame['object']) ? $frame['object']::class : ($frame['class'] ?? '');
                    $call = $frame['function'] === 'getIterator' ? "foreach over a $class" : $class . ($frame['type'] ?? '') . $frame['function'] . '()';
                    return "$call at {$frame['file']}:{$frame['line']}";
                }
            }
            return 'code of Cairo\'s own';
        }

        /**
         * The route of the request, as logs name it, when this is the fiber
         * that answers it.
         *
         * @param list<array<string, mixed>> $trace
         */
        private static function route(array $trace): ?string
        {
            foreach ($trace as $frame) {
                if (($frame['object'] ?? null) instanceof Answer && $frame['function'] === 'answer') {
                    return $frame['object']->route($frame['args'][0]);
                }
            }
            return null;
        }
    }
}
