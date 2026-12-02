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
 */

declare(strict_types=1);

namespace Cairo\Internal {

    use Cairo\Context;

    final class Transactions
    {
        /** A rollback's own time: what it may take whatever became of its request. */
        private const ROLLBACK_SECONDS = 5.0;

        /** @var array<int, array<int, \WeakReference<\PDO>>> by request in flight, the connections it began a transaction on, by object id */
        private static array $begun = [];

        /**
         * The request whose transaction is open on a connection. A connection
         * can be another request's before the one that used it has ended (a
         * pool's, once it is back): the end of a request rolls back only what
         * is still its own.
         *
         * @var \WeakMap<\PDO, int>|null
         */
        private static ?\WeakMap $owner = null;

        /** PDO::beginTransaction() began one on $pdo: it is the running request's to end. */
        public static function began(\PDO $pdo): void
        {
            $request = Context::own()->root();
            $id = $request->requestId;
            if ($id === 0) {
                return;   // outside any request: the thread's boot, a script without a scheduler
            }
            self::$owner ??= new \WeakMap();
            self::$owner[$pdo] = $id;
            $first = !isset(self::$begun[$id]);
            self::$begun[$id][spl_object_id($pdo)] = \WeakReference::create($pdo);
            if ($first) {
                $request->atEnd(static fn () => self::end($id));
            }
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

        /** The transaction on $pdo was committed or rolled back: it is nobody's any more. */
        public static function ended(\PDO $pdo): void
        {
            unset(self::$owner[$pdo]);
        }

        /** Request $id is over: what it began and left open is rolled back. */
        private static function end(int $id): void
        {
            $begun = self::$begun[$id];
            unset(self::$begun[$id]);
            foreach ($begun as $ref) {
                $pdo = $ref->get();
                try {
                    if ($pdo !== null && (self::$owner[$pdo] ?? 0) === $id && $pdo->inTransaction()) {
                        $pdo->rollBack();
                        error_log('cairo: a request ended with a PDO transaction open: rolled back');
                    }
                } catch (\Throwable $e) {
                    // A connection that could not answer is cut or gone, and the database rolls back with it.
                    error_log('cairo: a request ended with a PDO transaction open, and its rollback failed: ' . $e->getMessage());
                }
            }
        }
    }
}
