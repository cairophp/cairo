<?php
/**
 * What a wait throws when its context has ended: the deadline passed, the
 * context was canceled, a task of the request failed, or all of its tasks
 * waited for one another.
 */

declare(strict_types=1);

namespace Cairo\Context {

    abstract class ContextException extends \RuntimeException
    {
    }

    final class DeadlineExceeded extends ContextException
    {
        public function __construct()
        {
            parent::__construct('context deadline exceeded');
        }
    }

    final class Canceled extends ContextException
    {
        public function __construct()
        {
            parent::__construct('context canceled');
        }
    }

    /**
     * A task that the request started with go() let an exception out,
     * which getPrevious() returns. Cairo has logged it, and the request's
     * context has ended: this wait and every later one of the request
     * throws. A handler can catch it and still answer; what must wait on
     * the way out runs under Context::withoutCancel().
     */
    final class TaskFailed extends ContextException
    {
        public function __construct(\Throwable $cause)
        {
            parent::__construct('a task failed: ' . $cause->getMessage(), 0, $cause);
        }
    }

    /**
     * Every task of the request waited for another one of them (on a
     * channel, a lock, a WaitGroup, in await()) and no other code had what
     * they waited for, so nothing could ever wake them: Go's "all goroutines
     * are asleep - deadlock!". Cairo has logged where each task waited, and
     * the request's context has ended: this wait and every later one of the
     * request throws. Uncaught it is a 500.
     */
    final class Deadlock extends ContextException
    {
        public function __construct()
        {
            parent::__construct('all tasks of the request are asleep, and nothing can wake them');
        }
    }
}
