<?php
/**
 * Signals on a channel, for a program that `cairo run` runs: Cairo\Signal.
 */

declare(strict_types=1);

namespace Cairo {

    /**
     * A signal that the process gets from outside, and what brings it to a
     * program: notify() has it sent on a channel, as Go's signal.Notify().
     */
    enum Signal: int
    {
        /** The terminal has closed. */
        case HUP = 1;
        /** Ctrl-C. */
        case INT = 2;
        case QUIT = 3;
        /** For the program to give a meaning; for Cairo alone it is a reload. */
        case USR1 = 10;
        case USR2 = 12;
        /** The process is to stop: what Docker, systemd and `cairo admin stop` send. */
        case TERM = 15;
        /** The terminal has another size. */
        case WINCH = 28;

        /**
         * From now on each of the signals that arrives is sent on $channel,
         * and does nothing else: a program that takes TERM or INT ends by
         * itself, once it has shut its servers down.
         *
         *     $stop = new Channel(1);
         *     Signal::notify($stop, Signal::TERM, Signal::INT);
         *     go(function () use ($stop, $server) {
         *         $stop->recv();
         *         $server->shutdown();
         *     });
         *     $server->serve();
         *
         * Nothing waits for the channel: a signal that finds it full, or
         * without a buffer and nobody in recv(), is lost, so give it a
         * place for each signal that must not be. A signal goes to every
         * channel that it was asked for on. For the program and its tasks,
         * not for a request's handler.
         */
        public static function notify(Channel $channel, self $signal, self ...$more): void
        {
            Internal\Notified::on($channel, [$signal, ...$more]);
        }
    }
}

namespace Cairo\Internal {

    use Cairo\Channel;
    use Cairo\Context;
    use Cairo\Signal;

    /** @internal The channels of Signal::notify(), and the fiber that sends on them. */
    final class Notified
    {
        /** @var array<int, list<Channel>> the channels that each signal goes to */
        private static array $channels = [];

        /** @param non-empty-list<Signal> $signals */
        public static function on(Channel $channel, array $signals): void
        {
            if (!Main::isCaller()) {
                throw new \LogicException('Signal::notify() is for a program, the file that `cairo run` runs, and its tasks');
            }
            if (self::$channels === []) {
                // Under the program itself and not under the context of
                // whoever asks: a task, or a deadline, ends before it does.
                Scheduler::instance()->startFiber(self::watch(...), new Context(Main::$id, null));
            }
            foreach ($signals as $signal) {
                if (!isset(self::$channels[$signal->value])) {
                    self::$channels[$signal->value] = [];
                    Go::callNow('signals.notify', ['signal' => $signal->value]);
                }
                if (!in_array($channel, self::$channels[$signal->value], true)) {
                    self::$channels[$signal->value][] = $channel;
                }
            }
        }

        private static function watch(): void
        {
            while (true) {
                try {
                    $signal = Signal::from(Scheduler::instance()->call('signals.next', []));
                } catch (Context\Canceled) {
                    return;   // the program has ended
                }
                foreach (self::$channels[$signal->value] as $channel) {
                    try {
                        $channel->trySend($signal);
                    } catch (Channel\Closed) {
                        // Nobody listens there any more.
                    }
                }
            }
        }
    }
}
