<?php
/**
 * defer(): a call that runs when the function it is written in ends, as Go
 * has it. PHP's compiler gives each function that defers a variable that
 * holds a Deferred, and a finally that runs its calls (internal/core/defer.c);
 * the function here is for what the compiler does not see.
 */

declare(strict_types=1);

namespace Cairo {

    /**
     * Run $fn(...$args) when the function that this call is written in
     * ends: after its return value is known, when an exception leaves it,
     * and also when its request is stopped at its deadline, where PHP runs
     * no finally block. The last deferred runs first. The arguments are
     * taken now, as in Go. What the function's parameters and variables hold
     * is let go of after that (at the deadline, and in an arrow function, in
     * PHP's own order: name what $fn needs in it).
     *
     *     $lock->lock();
     *     defer($lock->unlock(...));
     *
     *     $file = fopen($path, 'r');
     *     defer(fclose(...), $file);
     *
     * Each function, method, closure and arrow function has its own: what
     * a closure defers runs when that closure ends, and what a generator
     * defers when the generator is done or gone. A loop defers once for
     * each turn, and all of it runs when the function ends, not the turn.
     *
     * Every deferred call runs, whatever became of the others. What one
     * throws leaves the function, with the exception that was on its way
     * as its previous. It cannot change what the function returns. A call
     * that has to wait after the request's deadline (a rollback) does so
     * under Context::withoutCancel().
     *
     * In a script outside every function, $fn runs when the script is over,
     * as with Context::defer(). So it does in a file that is included, also
     * by a function, whose code is outside every function. Two calls are refused with a LogicException,
     * because there is no end that $fn could run at: one that is not
     * written as a call (a closure made of defer(...), the name in a
     * variable), and one of server.php outside every function.
     */
    function defer(callable $fn, mixed ...$args): void
    {
        $caller = debug_backtrace(DEBUG_BACKTRACE_IGNORE_ARGS, 2)[1]['function'] ?? '';
        // The name of a file's own code, or none at all, is no function's.
        if (!match ($caller) { '', 'include', 'include_once', 'require', 'require_once' => true, default => false }) {
            throw new \LogicException('Cairo\defer() belongs to the function that the call is written in: call it by its name, as defer($fn)');
        }
        if (Context::own() === Context::background()) {
            throw new \LogicException('Cairo\defer() outside every function is for a script: nothing ends here that $fn could run at');
        }
        Context::defer(static fn () => $fn(...$args));
    }
}

namespace Cairo\Internal {

    /** @internal What one call of a function has deferred: a variable of that function, so it goes when the function ends, also where no finally runs. */
    final class Deferred
    {
        /** @var list<?callable> what cairo_run_deferred() takes: the first property */
        private array $calls = [];

        public function defer(callable $fn, mixed ...$args): void
        {
            $this->calls[] = $args === [] ? $fn : static fn (): mixed => $fn(...$args);
        }

        public function __destruct()
        {
            \cairo_run_deferred($this);
        }
    }
}
