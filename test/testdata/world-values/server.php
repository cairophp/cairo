<?php

// What a world keeps of the statics, checked from inside: a world that does
// not run keeps only the values that are not the declared ones, so each
// check is a value that is close to its declaration, or is the declared one
// again. /values answers with the checks that failed.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;
use Cairo\World;

use function Cairo\{async, await, sleep};

final class Numbers
{
    public static int $big = 1;
    public static float $zero = 0.0;
    public static int $back = 1;
    public static string $ref = 'x';
    public static int $unset;   // uninitialized: no value until a world gives it one
}

final class Lists
{
    /** @var list<string> */
    public static array $items = ['x'];
    public static string $text = 'x';
    public static ?object $held = null;
}

/** More statics than a world has room for at first. */
final class Many
{
    public static int $p0 = 0, $p1 = 0, $p2 = 0, $p3 = 0, $p4 = 0, $p5 = 0, $p6 = 0, $p7 = 0, $p8 = 0, $p9 = 0, $p10 = 0, $p11 = 0, $p12 = 0, $p13 = 0, $p14 = 0, $p15 = 0, $p16 = 0, $p17 = 0, $p18 = 0, $p19 = 0, $p20 = 0, $p21 = 0, $p22 = 0, $p23 = 0, $p24 = 0, $p25 = 0, $p26 = 0, $p27 = 0, $p28 = 0, $p29 = 0, $p30 = 0, $p31 = 0, $p32 = 0, $p33 = 0, $p34 = 0, $p35 = 0, $p36 = 0, $p37 = 0, $p38 = 0, $p39 = 0, $p40 = 0, $p41 = 0, $p42 = 0, $p43 = 0, $p44 = 0, $p45 = 0, $p46 = 0, $p47 = 0, $p48 = 0, $p49 = 0, $p50 = 0, $p51 = 0, $p52 = 0, $p53 = 0, $p54 = 0, $p55 = 0, $p56 = 0, $p57 = 0, $p58 = 0, $p59 = 0, $p60 = 0, $p61 = 0, $p62 = 0, $p63 = 0, $p64 = 0, $p65 = 0, $p66 = 0, $p67 = 0, $p68 = 0, $p69 = 0;
}

/** Counts in a global, which every world shares, when it is freed. */
final class Tracked
{
    public function __destruct()
    {
        $GLOBALS['freed']++;
    }
}

/**
 * @param Closure(string, bool): void $check
 */
function values(Closure $check): void
{
    $a = new World();
    $b = new World();
    $declared = Lists::$held;
    $box = new stdClass();   // holds a reference to a static across worlds
    $a->run(static function () use ($box): void {
        Numbers::$big = 1 + (1 << 32);   // the same low 32 bits as declared
        Numbers::$zero = -0.0;           // == 0.0, other bits
        Numbers::$back = 7;
        Numbers::$back = 1;              // the declared value again
        $box->ref = &Numbers::$ref;
        $box->ref = 'a';
        Numbers::$unset = 5;
        Lists::$items[] = 'a';           // in place, on the declared array
        Lists::$text .= 'a';
        Lists::$held = new stdClass();
        Lists::$held = null;             // the declared value again
    });
    $b->run(static function () use ($check): void {
        $check('another world has the declared int', Numbers::$big === 1);
        $check('another world has the declared float', fdiv(1, Numbers::$zero) === INF);
        $check('another world has the declared reference target', Numbers::$ref === 'x');
        try {
            $value = Numbers::$unset;
            $check('another world has the uninitialized static', false);
        } catch (Error) {
        }
        $check('another world has the declared array', Lists::$items === ['x']);
        $check('another world has the declared string', Lists::$text === 'x');
        Numbers::$back = 9;
        Numbers::$ref = 'b';
        Lists::$items[] = 'b';
        Lists::$held = new stdClass();
    });
    $bHeld = $b->run(static fn (): ?object => Lists::$held);
    $a->run(static function () use ($check, $box): void {
        $check('an int that differs past 32 bits', Numbers::$big === 1 + (1 << 32));
        $check('minus zero', fdiv(1, Numbers::$zero) === -INF);
        $check('a value set back to the declared one', Numbers::$back === 1);
        $check('the uninitialized static it gave a value', Numbers::$unset === 5);
        $check('its array', Lists::$items === ['x', 'a']);
        $check('its string', Lists::$text === 'xa');
        $check('an object set back to the declared null', Lists::$held === null);
        $check('its reference target', Numbers::$ref === 'a');
        $box->ref = 'c';
        $check('a reference to a static is still one', Numbers::$ref === 'c');
    });
    $b->run(static function () use ($check, $bHeld): void {
        $check('the other world kept its values', Numbers::$back === 9 && Numbers::$ref === 'b'
            && Lists::$items === ['x', 'b'] && Lists::$held === $bHeld);
        Lists::$held = $GLOBALS['boot'];   // the object the thread had at boot
    });
    $b->run(static fn () => $check('the object it had at boot', Lists::$held === $GLOBALS['boot']));
    $check('outside every world the statics are as declared', Numbers::$big === 1 && fdiv(1, Numbers::$zero) === INF
        && Numbers::$back === 1 && Numbers::$ref === 'x' && Lists::$items === ['x'] && Lists::$text === 'x'
        && Lists::$held === $declared);

    // Many values in many worlds, which switch while they wait.
    $many = new ReflectionClass(Many::class);
    $worlds = [];
    for ($w = 0; $w < 20; $w++) {
        $worlds[$w] = new World();
        $worlds[$w]->run(static function () use ($many, $w): void {
            for ($i = 0; $i < 70; $i++) {
                $many->setStaticPropertyValue("p$i", $w * 1000 + $i);
            }
        });
    }
    $tasks = [];
    foreach (array_reverse($worlds, true) as $w => $world) {
        $tasks[$w] = async(static fn (): bool => $world->run(static function () use ($many, $w): bool {
            sleep(0.01);   // the other tasks run meanwhile, each in its world
            for ($i = 0; $i < 70; $i++) {
                if ($many->getStaticPropertyValue("p$i") !== $w * 1000 + $i) {
                    return false;
                }
            }
            return true;
        }));
    }
    foreach ($tasks as $w => $task) {
        $check("world $w has its 70 values after a wait", await($task));
    }
    $check('outside every world the 70 are as declared', array_sum($many->getStaticProperties()) === 0);

    // A world that is gone frees what it kept, and only that.
    $freed = $GLOBALS['freed'];
    $gone = new World();
    $gone->run(static function (): void {
        Lists::$held = new Tracked();
    });
    unset($gone);
    (new World())->run(static fn () => null);
    $check('a world that is gone frees its values', $GLOBALS['freed'] === $freed + 1);
}

$GLOBALS['freed'] = 0;
$GLOBALS['boot'] = new stdClass();

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/values', static function (): Response {
    $failed = [];
    $checks = 0;
    $check = static function (string $what, bool $ok) use (&$failed, &$checks): void {
        $checks++;
        if (!$ok) {
            $failed[] = $what;
        }
    };
    values($check);
    return Response::json(['failed' => $failed, 'checks' => $checks]);
});

return $app;
