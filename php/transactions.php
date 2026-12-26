<?php
/**
 * A PDO transaction ends with the request that began it
 * (internal/sapi/pdo_transactions.c calls in from PDO::beginTransaction(),
 * PDO::commit() and PDO::rollBack()).
 *
 * Under PHP-FPM a request's connections close with it, and the database
 * rolls back what was left open. Here a connection can outlive its request
 * (the booted app of a framework keeps it, a pool, a static), so a
 * transaction that a request began and did not end, because its code threw
 * past the commit or was stopped at its deadline, would stay open on it: the
 * next request's writes would go into it and never be committed, and its
 * locks would be held.
 *
 * What ends a transaction is what ends the code that began it: its request,
 * for a task that outlived its request the task, and on an offload thread,
 * whose one PHP request runs the jobs of every request, the job.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    use Cairo\Context;

    final class Transactions
    {
        /** A rollback's own time: what it may take whatever became of its request. */
        private const ROLLBACK_SECONDS = 5.0;
        /** The key of an offload job: its thread has no request, and runs one job at a time. */
        private const JOB = 0;

        /**
         * The connections that a transaction was begun on and whose end is
         * still to come, by object id, under the key of what ends them: a
         * request in flight by its id, an offload job by 0, a task that
         * outlived its request by a number below 0.
         *
         * @var array<int, array<int, \WeakReference<\PDO>>>
         */
        private static array $begun = [];

        /**
         * The key whose transaction is open on a connection. A connection
         * can be another request's before the one that used it has ended (a
         * pool's, once it is back): the end of a request rolls back only what
         * is still its own.
         *
         * @var \WeakMap<\PDO, int>|null
         */
        private static ?\WeakMap $owner = null;

        /** @var \WeakMap<Context, int>|null the key of each task whose transactions end with the task, not with its request */
        private static ?\WeakMap $tasks = null;

        /**
         * The task that began the transaction open on a connection, where a
         * task of the request began it: the request's end leaves a
         * transaction alone that the task is still in.
         *
         * @var \WeakMap<\PDO, \WeakReference<Context>>|null
         */
        private static ?\WeakMap $by = null;
        private static int $lastTask = 0;
        /** This offload thread ends its jobs' transactions already. */
        private static bool $jobs = false;

        /** PDO::beginTransaction() began one on $pdo: it is the running code's to end. */
        public static function began(\PDO $pdo): void
        {
            $own = Context::own();
            $request = $own->root();
            $key = $request->requestId;
            $ends = $request;
            if ($key === 0) {
                if (!self::inJob()) {
                    return;   // outside any request: the thread's boot, a script without a scheduler
                }
                $key = self::JOB;
                $ends = null;   // afterJob() does
            } elseif ($own !== $request && ($request->finished() || Context::current()->free)) {
                // A task that outlives its request, or is made to (it runs
                // under withoutCancel()): the request's end is past or not
                // the task's, and the task's own is to come.
                self::$tasks ??= new \WeakMap();
                $key = self::$tasks[$own] ??= --self::$lastTask;
                $ends = $own;
            }
            self::$by ??= new \WeakMap();
            if ($own !== $request && $ends === $request) {
                self::$by[$pdo] = \WeakReference::create($own);
            } else {
                unset(self::$by[$pdo]);
            }
            self::note($pdo, $key, $ends);
        }

        /** The transaction open on $pdo ends with what $key names, which $ends ends. */
        private static function note(\PDO $pdo, int $key, ?Context $ends): void
        {
            self::$owner ??= new \WeakMap();
            self::$owner[$pdo] = $key;
            $first = !isset(self::$begun[$key]);
            self::$begun[$key][spl_object_id($pdo)] = \WeakReference::create($pdo);
            if ($first) {
                $ends?->atEnd(static fn () => self::end($key));
            }
        }

        /**
         * Where the request ends while a task of its own that began the
         * transaction on $pdo still runs, the transaction is the task's to
         * end: it is handed to the task's end. Whether it was.
         */
        private static function handedToTask(\PDO $pdo): bool
        {
            $task = (self::$by[$pdo] ?? null)?->get();
            if ($task === null || $task->finished()) {
                return false;
            }
            self::$tasks ??= new \WeakMap();
            self::note($pdo, self::$tasks[$task] ??= --self::$lastTask, $task);
            return true;
        }

        /** Whether an offload job runs, whose end ends what it began (from the first one that begins a transaction on). */
        private static function inJob(): bool
        {
            $worker = OffloadWorker::current();
            if ($worker !== null && !self::$jobs) {
                self::$jobs = true;
                $worker->afterJob(static function (): void {
                    if (isset(self::$begun[self::JOB])) {
                        self::end(self::JOB);
                    }
                });
            }
            return $worker !== null;
        }

        /**
         * PDO::rollBack() on $pdo, under a context that the end of the
         * request does not end: a rollback is what code does on its way out
         * of a request that was canceled or is past its deadline, and one
         * that is refused or cut in the middle leaves the caller believing
         * in a transaction that the database has given up. Null where the
         * caller is to run PDO's own: outside a request, and inside this
         * very call.
         */
        public static function rollBack(\PDO $pdo): ?bool
        {
            $ctx = Context::current();
            if ($ctx->requestId === 0 || $ctx->free) {
                return null;
            }
            $done = $ctx->withoutCancel(self::ROLLBACK_SECONDS)->run(static fn (): bool => $pdo->rollBack());
            self::ended($pdo);
            return $done;
        }

        /**
         * The transaction on $pdo was committed or rolled back, or $pdo was
         * handed on with none open (a pool's connection that came back): it
         * is nobody's any more.
         */
        public static function ended(\PDO $pdo): void
        {
            unset(self::$owner[$pdo]);
            if (self::$by !== null) {
                unset(self::$by[$pdo]);
            }
        }

        /** What $key stands for is over: what it began and left open is rolled back. */
        private static function end(int $key): void
        {
            $begun = self::$begun[$key] ?? [];
            unset(self::$begun[$key]);
            $what = $key > 0 ? 'a request' : ($key === self::JOB ? 'an offload job' : 'a task that outlived its request');
            foreach ($begun as $ref) {
                $pdo = $ref->get();
                try {
                    if ($pdo === null || (self::$owner[$pdo] ?? null) !== $key || !$pdo->inTransaction()) {
                        continue;
                    }
                    if ($key > 0 && self::handedToTask($pdo)) {
                        continue;
                    }
                    if (!$pdo->rollBack()) {
                        throw new \RuntimeException('rollBack() returned false');
                    }
                    self::ended($pdo);
                    \cairo_log('cairo: ' . $what . ' ended with a PDO transaction open: rolled back');
                } catch (\Throwable $e) {
                    // A connection that could not answer is cut or gone, and the database rolls back with it.
                    \cairo_log('cairo: ' . $what . ' ended with a PDO transaction open, and its rollback failed: ' . $e->getMessage());
                }
            }
        }
    }
}
