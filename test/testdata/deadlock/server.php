<?php

// Requests whose tasks all wait, for test/deadlock_test.go: under /stuck/
// nothing can wake them, and under /waits/ something still can.
// CAIRO_MODE=isolated or classic serves it in that mode.

declare(strict_types=1);

use Cairo\App;
use Cairo\Channel;
use Cairo\Context;
use Cairo\Context\Canceled;
use Cairo\Context\ContextException;
use Cairo\Context\DeadlineExceeded;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Sync\Cond;
use Cairo\Sync\Group;
use Cairo\Sync\Mutex;
use Cairo\Sync\Semaphore;
use Cairo\Sync\WaitGroup;
use Cairo\Task;

use function Cairo\all;
use function Cairo\async;
use function Cairo\await;
use function Cairo\go;
use function Cairo\select;
use function Cairo\sleep;

/** What requests leave for one another. */
final class Shared
{
    public static ?Channel $channel = null;
    public static ?Context $context = null;
    public static ?Context $cancelable = null;
    public static ?Task $task = null;
    public static ?Channel $included = null;
    public static ?Channel $nested = null;
    public static ?Channel $template = null;
    public static ?Channel $evaluated = null;
    public static ?Channel $locks = null;
}

/** A view as template engines render one: a file with extracted variables. */
final class Page
{
    /** @param array<string, mixed> $values */
    public function render(array $values): string
    {
        extract($values);
        ob_start();
        include __DIR__ . '/page.php';
        return (string) ob_get_clean();
    }
}

/** Something of the app's that has a channel. */
final class Inbox
{
    public function __construct(public readonly Channel $messages = new Channel())
    {
    }
}

$stuck = [
    'recv' => static fn (): mixed => (new Channel())->recv(),
    'send' => static fn (): mixed => (new Channel())->send(['nobody', 'takes', 'it']),
    'foreach' => static function (): int {
        $numbers = new Channel();
        go(function () use ($numbers): void {
            $numbers->send(1);
            $numbers->send(2);   // and never closes it
        });
        $sum = 0;
        foreach ($numbers as $n) {
            $sum += $n;
        }
        return $sum;
    },
    'waitgroup' => static function (): void {
        $wg = new WaitGroup();
        $wg->add(2);
        go($wg->done(...));
        $wg->wait();
    },
    'group' => static function (): void {
        $group = new Group();
        $never = new Channel();
        foreach ([1, 2] as $_) {
            $group->go(fn () => $never->recv());
        }
        $group->wait();
    },
    'locks' => static function (): void {
        [$a, $b, $wg] = [new Mutex(), new Mutex(), new WaitGroup()];
        foreach ([[$a, $b], [$b, $a]] as [$first, $second]) {
            $wg->go(function () use ($first, $second): void {
                $first->lock();
                sleep(0.01);
                $second->lock();
            });
        }
        $wg->wait();
    },
    'relock' => static function (): void {
        $lock = new Mutex();
        $lock->lock();
        $lock->lock();
    },
    'semaphore' => static function (): void {
        $places = new Semaphore(2);
        $places->acquire();
        $places->acquire(2);
    },
    'select' => static fn (): mixed => select(['in' => new Channel(), 'out' => [new Channel(), 5]]),
    'await' => static fn (): mixed => await(async(fn () => (new Channel())->recv())),
    'await-itself' => static function (): mixed {
        $task = null;
        $task = async(static function () use (&$task): mixed {
            sleep(0.01);
            return await($task);
        });
        return await($task);
    },
    'await-in-a-ring' => static function (): mixed {
        $tasks = new ArrayObject();
        foreach ([0, 1, 2] as $i) {
            $tasks[$i] = async(static function () use ($tasks, $i): mixed {
                sleep(0.01);
                return await($tasks[($i + 1) % 3]);
            });
        }
        return await($tasks[0]);
    },
    'all' => static fn (): mixed => await(all([async(fn () => (new Channel())->recv()), async(fn () => 1)])),
    'scope' => static fn (Context $ctx): mixed => $ctx->withCancel()->run(fn () => (new Channel())->recv()),
    'value' => static function (): mixed {
        Context::set('messages', new Channel());
        return Context::get('messages')->recv();
    },
    'object' => static function (): void {
        [$inbox, $wg] = [new Inbox(), new WaitGroup()];
        for ($i = 0; $i < 50; $i++) {
            $wg->go(fn () => $inbox->messages->recv());
        }
        $wg->wait();
    },
    'generator' => static function (): int {
        $messages = new Channel();
        $values = (function () use ($messages): Generator {
            yield 1;
            yield $messages->recv();
        })();
        return array_sum(iterator_to_array($values));
    },
    // A file that a function includes has that function's variables.
    'include' => static function (): mixed {
        $messages = new Channel();
        return include __DIR__ . '/wait.php';
    },
    'include-in-include' => static function (): mixed {
        $messages = new Channel();
        return include __DIR__ . '/nested.php';
    },
    'include-in-a-generator' => static function (): int {
        $values = (function (): Generator {
            $messages = new Channel();
            yield include __DIR__ . '/wait.php';
        })();
        return array_sum(iterator_to_array($values));
    },
    'eval' => static function (): mixed {
        $messages = new Channel();
        return eval('return $messages->recv();');
    },
];

$waits = [
    // Another request has what these wait for: /wake sends, or ends it.
    'static' => static fn (): mixed => (Shared::$channel = new Channel())->recv(),
    'kept-context' => static function (Context $ctx): mixed {
        Context::set('messages', new Channel());
        Shared::$context = $ctx;
        return Context::get('messages')->recv();
    },
    'include' => static function (): mixed {
        $messages = Shared::$included = new Channel();
        return include __DIR__ . '/wait.php';
    },
    'include-in-include' => static function (): mixed {
        $messages = Shared::$nested = new Channel();
        return include __DIR__ . '/nested.php';
    },
    'template' => static function (): string {
        return (new Page())->render(['messages' => Shared::$template = new Channel()]);
    },
    'eval' => static function (): mixed {
        $messages = Shared::$evaluated = new Channel();
        return eval('return $messages->recv();');
    },
    // The task of another request holds the lock that this one waits for,
    // and nothing leads to the lock any more: it is unlocked as that task ends.
    'lock' => static function (): string {
        $lock = new Mutex();
        Shared::$locks = new Channel(1);
        Shared::$locks->send($lock);
        sleep(0.3);   // /waits/lock-holder has it by now
        $lock->lock();
        return 'unlocked';
    },
    'lock-holder' => static function (): string {
        sleep(0.1);
        (static fn () => Shared::$locks->recv()->lock())();
        sleep(4.0);
        return 'held it';
    },
    'canceled' => static function (Context $ctx): string {
        try {
            return (Shared::$cancelable = $ctx->withCancel())->run(fn () => (new Channel())->recv());
        } catch (Canceled) {
            return 'canceled';
        }
    },
    // These have a limit of their own.
    'timeout' => static function (Context $ctx): string {
        try {
            return $ctx->withTimeout(3.0)->run(fn () => (new Channel())->recv());
        } catch (DeadlineExceeded) {
            return 'timeout';
        }
    },
    'select' => static fn (): mixed => select([new Channel()], 3.0)[0],
    // One task of these is not asleep for good.
    'sleeper' => static function (): string {
        $late = new Channel();
        go(function () use ($late): void {
            sleep(3.0);
            $late->send('late');
        });
        return $late->recv();
    },
    'task' => static function (): string {
        Shared::$task = async(function (): string {
            sleep(3.0);
            return 'the task of another request';
        });
        return await(Shared::$task);
    },
    'other-task' => static function (): string {
        sleep(0.1);   // /waits/task has started it by now
        $done = new Channel();
        go(fn () => $done->recv());
        $found = await(Shared::$task);
        $done->send(true);
        return $found;
    },
];

// These wait for good, and the detector does not see that they do.
$unseen = [
    'done' => static fn (Context $ctx): mixed => $ctx->done()->recv(),
    'cond' => static function (): void {
        $lock = new Mutex();
        $lock->lock();
        (new Cond($lock))->wait();
    },
    'named' => static fn (): mixed => Channel::named('nobody sends')->recv(),
];

if (getenv('CAIRO_LOADER') !== false) {
    // A class loader that is asked first and refuses what it does not know,
    // with an exception or with the end of the script.
    spl_autoload_register(static function (string $class): void {
        if (str_starts_with($class, 'Cairo\\Internal\\Deadlock')) {
            getenv('CAIRO_LOADER') === 'exit' ? exit(1) : throw new RuntimeException("no class $class");
        }
    }, prepend: true);
}

$app = new App();
$app->threads(1)->concurrency(getenv('CAIRO_MODE') ?: 'fibers');
$http = $app->http(getenv('CAIRO_HTTP') ?: '127.0.0.1:8080');

foreach (['stuck' => $stuck, 'waits' => $waits, 'unseen' => $unseen] as $kind => $cases) {
    foreach ($cases as $name => $case) {
        $http->get("/$kind/$name", static function (Request $req, Context $ctx) use ($case): Response {
            try {
                return Response::text((string) json_encode($case($ctx)));
            } catch (ContextException $e) {
                return Response::text($e::class . ': ' . $e->getMessage());
            }
        });
    }
}

$http->get('/stuck-uncaught', fn (): Response => Response::json((new Channel())->recv()));

// Answered at once; a task that outlives the request is stuck then.
$http->get('/stuck-later', function (Request $req, Context $ctx): Response {
    go(fn () => $ctx->withoutCancel(60.0)->run(fn () => (new Channel())->recv()));
    return Response::text('answered');
});

$http->get('/wake', function (): Response {
    foreach ([Shared::$channel, Shared::$included, Shared::$nested, Shared::$template, Shared::$evaluated] as $channel) {
        $channel?->send('sent by another request');
    }
    Shared::$context?->run(fn () => Context::get('messages')->send('sent by another request'));
    Shared::$cancelable?->cancel();
    return Response::text('woken');
});

return $app;
