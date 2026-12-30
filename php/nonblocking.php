<?php
/**
 * Which extensions' waits suspend the fiber (nonblock.c), and how the
 * fibers of a thread take turns in one that was not reviewed.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    use Cairo\App;
    use Cairo\Context;

    /** The list a request thread gives to cairo_nonblocking(): name => flags. */
    final class NonBlocking
    {
        /** Fibers of a thread are inside the entry at the same time. */
        public const CONCURRENT = 1;
        /** One fiber of a thread at a time: the others wait at its functions (Turns). */
        public const TURNS = 2;
        /** PHP code speaks the protocol: a wait that a context ends leaves the socket open. */
        public const RAW = 4;
        /** Only pipes, terminals, locks and syncs: a stream's own socket is the entry's that connected it, or nobody's. */
        public const PIPES = 8;
        /** One fiber of a thread at a time on each connection: the object a call is made on, or the connection it belongs to. */
        public const EACH = 16;
        /** Only the library's sleeps and its waits in flock(): its other calls stay on the thread. */
        public const SLEEPS = 32;

        /**
         * Reviewed: these functions keep no lock and nothing of the thread
         * across a wait. The stream functions are every wrapper's, so they
         * cover what PHP's own hooks do not: the pipes of a child process,
         * standard input, a terminal, and a named pipe, whose opening waits
         * for the other side (fifo_open.c). SplFileObject's are named one by
         * one: the whole extension listed would have the end of each of its
         * objects go through Cairo. A child's end is waited for in
         * pcntl_wait.c.
         * The last ones wait inside libc, where a thread of Go's makes the
         * call (nonblock_libc.c), or for a semaphore or a message queue,
         * which the fiber asks for again (nonblock_sysv.c). Of a session
         * only the wait for its lock is here: another extension's save
         * handler can have one connection for all of a thread's sessions.
         */
        public const DEFAULT = [
            'standard:stream_select' => self::CONCURRENT | self::RAW,
            'standard:proc_close' => self::CONCURRENT | self::RAW,
            'pcntl:pcntl_wait' => self::CONCURRENT | self::RAW,
            'pcntl:pcntl_waitpid' => self::CONCURRENT | self::RAW,
            'pcntl:pcntl_waitid' => self::CONCURRENT | self::RAW,
            'standard:shell_exec' => self::CONCURRENT | self::RAW,
            'standard:exec' => self::CONCURRENT | self::RAW,
            'standard:system' => self::CONCURRENT | self::RAW,
            'standard:passthru' => self::CONCURRENT | self::RAW,
            'standard:stream_socket_accept' => self::CONCURRENT | self::RAW,
            'standard:flock' => self::CONCURRENT | self::RAW,
            'spl:splfileobject::flock' => self::CONCURRENT | self::RAW,
            'standard:fsync' => self::CONCURRENT | self::RAW,
            'standard:fdatasync' => self::CONCURRENT | self::RAW,
            'standard:fread' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:fgets' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:fgetc' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:fgetcsv' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:fscanf' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:fpassthru' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:stream_get_line' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:stream_get_contents' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:stream_copy_to_stream' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:fopen' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:file_get_contents' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:file' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:readfile' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:copy' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:md5_file' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:sha1_file' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:fwrite' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:fputs' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:fputcsv' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:fprintf' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:vfprintf' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:file_put_contents' => self::CONCURRENT | self::RAW | self::PIPES,
            'hash:hash_file' => self::CONCURRENT | self::RAW | self::PIPES,
            'hash:hash_hmac_file' => self::CONCURRENT | self::RAW | self::PIPES,
            'hash:hash_update_file' => self::CONCURRENT | self::RAW | self::PIPES,
            'hash:hash_update_stream' => self::CONCURRENT | self::RAW | self::PIPES,
            'spl:splfileobject::__construct' => self::CONCURRENT | self::RAW | self::PIPES,
            'spl:splfileobject::fread' => self::CONCURRENT | self::RAW | self::PIPES,
            'spl:splfileobject::fgets' => self::CONCURRENT | self::RAW | self::PIPES,
            'spl:splfileobject::fgetc' => self::CONCURRENT | self::RAW | self::PIPES,
            'spl:splfileobject::fgetcsv' => self::CONCURRENT | self::RAW | self::PIPES,
            'spl:splfileobject::fscanf' => self::CONCURRENT | self::RAW | self::PIPES,
            'spl:splfileobject::fpassthru' => self::CONCURRENT | self::RAW | self::PIPES,
            'spl:splfileobject::current' => self::CONCURRENT | self::RAW | self::PIPES,
            'spl:splfileobject::next' => self::CONCURRENT | self::RAW | self::PIPES,
            'spl:splfileobject::valid' => self::CONCURRENT | self::RAW | self::PIPES,
            'spl:splfileobject::rewind' => self::CONCURRENT | self::RAW | self::PIPES,
            'spl:splfileobject::seek' => self::CONCURRENT | self::RAW | self::PIPES,
            'spl:splfileobject::fwrite' => self::CONCURRENT | self::RAW | self::PIPES,
            'spl:splfileobject::fputcsv' => self::CONCURRENT | self::RAW | self::PIPES,
            'standard:pclose' => self::CONCURRENT | self::RAW,
            'standard:mail' => self::CONCURRENT | self::RAW,
            'mbstring:mb_send_mail' => self::CONCURRENT | self::RAW,
            'standard:dns_get_record' => self::CONCURRENT | self::RAW,
            'standard:checkdnsrr' => self::CONCURRENT | self::RAW,
            'standard:dns_check_record' => self::CONCURRENT | self::RAW,
            'standard:getmxrr' => self::CONCURRENT | self::RAW,
            'standard:dns_get_mx' => self::CONCURRENT | self::RAW,
            'standard:gethostbyaddr' => self::CONCURRENT | self::RAW,
            'sysvsem:sem_get' => self::CONCURRENT | self::RAW,
            'sysvsem:sem_acquire' => self::CONCURRENT | self::RAW,
            'sysvmsg:msg_send' => self::CONCURRENT | self::RAW,
            'sysvmsg:msg_receive' => self::CONCURRENT | self::RAW,
            'session' => self::CONCURRENT | self::RAW | self::SLEEPS,
        ];

        /**
         * Extensions whose waits were measured to hold the thread, and the
         * level each has when it is loaded and the app says nothing of it
         * (Hook::LOADED). One fiber at a time on each connection where that
         * was measured right with fibers on connections of their own and
         * on one they share, the objects that share a connection being
         * tied to it (nonblock_roots.c). The others keep something for the
         * whole thread, or failed with many connecting at once, and take
         * turns, which was right for every one of them. SQLite is
         * here for its sleeps, which are its wait for a lock: a fiber that
         * holds one and waits could not run to give it back while another
         * slept on the thread. Its syncs stay on the thread, because a
         * listed one is a Go operation and made a commit take half as long
         * again. Not dba: no level made it faster.
         * redis (phpredis) is here for its gate alone: its waits are those
         * of PHP's streams, which suspend the fiber listed or not, so a
         * client that fibers share was read by one while another had sent
         * its command, and each got the other's reply. The gate measured
         * no cost for a call (1,077 requests a second of 50 commands each
         * against 1,074).
         */
        public const LOADED = [
            'sockets' => self::EACH, 'ftp' => self::EACH, 'ldap' => self::EACH, 'gearman' => self::EACH,
            'http' => self::EACH, 'pdo:dblib' => self::EACH, 'pdo:odbc' => self::EACH,
            'pdo:sqlsrv' => self::EACH, 'pdo:firebird' => self::EACH,
            'memcached' => self::EACH, 'mongodb' => self::EACH, 'redis' => self::EACH, 'ssh2' => self::EACH,
            'sqlsrv' => self::EACH, 'odbc' => self::EACH, 'amqp' => self::EACH,
            'pdo:sqlite' => self::EACH | self::SLEEPS, 'sqlite3' => self::EACH | self::SLEEPS,
            'imap' => self::TURNS, 'pdo:oci' => self::TURNS, 'oci8' => self::TURNS, 'snmp' => self::TURNS,
            'grpc' => self::TURNS, 'smbclient' => self::TURNS, 'gnupg' => self::TURNS,
        ];

        /** Extensions that hand PHP code a socket: nothing of theirs is mid-answer when a wait ends. */
        private const RAW_EXTENSIONS = ['standard' => true, 'sockets' => true];

        /**
         * How many fibers of a thread a concurrent entry lets in when the
         * app names no number. Oracle's client ends the process at the
         * 22nd statement under way on one thread.
         */
        private const LIMITS = ['pdo:oci' => 16];

        /**
         * @param array<string, int> $listed App::nonBlocking()'s entries => fibers inside at once (1: turns, 0: any number, -1: one on each connection)
         * @param array<string, true> $blocked App::blocking()'s names, which are on no list
         * @param bool $loaded whether the loaded extensions of LOADED are listed (Hook::LOADED)
         * @return array<string, int> name => flags, with a concurrent entry's limit above them
         */
        public static function entries(array $listed, array $blocked = [], bool $loaded = false): array
        {
            $entries = self::DEFAULT;
            foreach ($loaded ? self::LOADED : [] as $name => $level) {
                [$extension, $driver] = \explode(':', $name, 2) + [1 => null];
                if (\extension_loaded($driver === null ? $extension : 'pdo_' . $driver)) {
                    $entries[$name] = $level | (isset(self::RAW_EXTENSIONS[$extension]) ? self::RAW : 0);
                }
            }
            // What the app lists comes over that: its level is the entry's.
            foreach ($listed as $name => $atOnce) {
                $extension = \explode(':', $name, 2)[0];
                $raw = isset(self::RAW_EXTENSIONS[$extension]) ? self::RAW : 0;
                $atOnce = $atOnce === 0 ? self::LIMITS[$name] ?? 0 : $atOnce;
                $entries[$name] = $raw | match ($atOnce) {
                    -1 => self::EACH,
                    1 => self::TURNS,
                    default => self::CONCURRENT | $atOnce << 8,
                };
            }
            return \array_diff_key($entries, $blocked);
        }
    }

    /**
     * The fibers of this thread that wait for their turn in an extension,
     * for a place in one with a limit (nb_turn() in nonblock.c, which
     * knows who is inside) or for a connection (nonblock_each.c).
     */
    final class Turns
    {
        /** @var array<int, array<int, Waiter>> a gate (an entry's number, a connection's address) => the fibers at it, first come first */
        private static array $queues = [];

        /**
         * Park the current fiber at $gate until next() wakes it. Throws when
         * its context ends first.
         */
        public static function wait(int $gate): void
        {
            if (Scheduler::onStack()) {
                \Cairo\await(\Cairo\async(static fn () => self::wait($gate)));
                return;
            }
            $ctx = Context::current();
            $waiter = new Waiter();
            $key = \spl_object_id($waiter);
            self::$queues[$gate][$key] = $waiter;
            try {
                $ended = Scheduler::instance()->waits->park($ctx, -1.0, $waiter, Waits::PARKED);
            } finally {
                unset(self::$queues[$gate][$key]);
                // A connection's gate goes with it: no empty queue stays for each.
                if ((self::$queues[$gate] ?? null) === []) {
                    unset(self::$queues[$gate]);
                }
            }
            // A fiber that next() woke has the turn, whatever became of its context.
            if ($ended !== null && !$waiter->done) {
                throw Waits::exceptionOf($ctx, $ended);
            }
        }

        /** A fiber inside left: wake the first at $gate. */
        public static function next(int $gate): void
        {
            foreach (self::$queues[$gate] ?? [] as $key => $waiter) {
                unset(self::$queues[$gate][$key]);
                $waiter->wake(0, null, true);
                return;
            }
        }
    }

    Scheduler::onStart(static function (Scheduler $scheduler): void {
        settleNonBlocking($scheduler->app());
    });
    foreach (['hooks', 'nonBlocking', 'blocking', 'detectBlocking'] as $setting) {
        Main::onSetting($setting, static function (App $app): void {
            Hooks::$flags = null;
            if (settleNonBlocking($app) < 0) {
                throw new \LogicException('Cairo\Config: a task of the program is in a call of an extension that takes turns: make the settings of hooks and extensions before the tasks start');
            }
        });
    }

    /** The thread's list, as $app says; -1 and as it was when a fiber is inside a call that takes turns. */
    function settleNonBlocking(App $app): int
    {
        // With the hook off nothing is listed, and detectBlocking() still
        // names the function behind a call that held the thread.
        $on = ($app->hookFlags() & \Cairo\Hook::EXTENSIONS) !== 0;
        $loaded = ($app->hookFlags() & \Cairo\Hook::LOADED) !== 0;
        return \cairo_nonblocking(
            $on ? NonBlocking::entries($app->nonBlockingList(), $app->blockingList(), $loaded) : [],
            $app->blockingAfter(),
        );
    }

    // An offload thread runs one job at a time and waits with it: nothing is
    // listed there.
    OffloadWorker::onStart(static function (): void {
        \cairo_nonblocking([]);
    });
}
