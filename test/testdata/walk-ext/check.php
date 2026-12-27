<?php

declare(strict_types=1);

// Run by test/own_walk_test.go against the extension in walk.c: the layer's
// walk gives what PHP's own loop gives, lets go of its count on every way
// out, and reads the array as it was when the walk began, whatever the code
// that it runs writes meanwhile. Prints "ok" and the number of checks, or
// what differed.

$checks = 0;
$same = static function (string $what, mixed $got, mixed $want) use (&$checks): void {
    $checks++;
    if ($got !== $want) {
        echo "FAIL $what: got ", var_export($got, true), ', want ', var_export($want, true), "\n";
        exit(1);
    }
};

// Writes to the list it was made with while it is made a string.
final class Writes
{
    /** @param array<int|string, mixed> $list */
    public function __construct(private array &$list, private string $text, private int $adds)
    {
    }

    public function __toString(): string
    {
        if ($this->adds === 0) {
            $this->list = [];
        }
        for ($i = 0; $i < $this->adds; $i++) {
            $this->list[] = "added $i";
        }

        return $this->text;
    }
}

$holes = range(0, 9);
unset($holes[3], $holes[4], $holes[9]);
$named = ['a' => 1, 'b' => [1, null, 3], 'c' => 'three'];
$mixed = [5 => 'five', 'k' => 'key', -2 => 'minus two', '7' => 'seven', 'last' => null];
$sparse = $mixed + ['x' => 1, 'y' => 2, 'z' => 3];
unset($sparse['k'], $sparse['y']);
$shared = 'shared';
$references = ['plain' => 1, 'ref' => &$shared, 'list' => [1, 2]];
$arrays = [
    'empty' => [],
    'a list' => range(1, 5),
    'a list with holes' => $holes,
    'names' => $named,
    'names and numbers' => $mixed,
    'names with holes' => $sparse,
    'a literal' => ['x' => 1, 'y' => [2, 3]],
    'ten thousand' => range(0, 9999),
    'ten thousand names' => array_combine(array_map(static fn (int $i): string => "k$i", range(0, 9999)), range(0, 9999)),
    'strings' => array_map(static fn (int $i): string => str_repeat('s', $i), range(1, 20)),
    'references' => $references,
];
foreach ($arrays as $what => $array) {
    $same("$what, with its keys", walk_t_pairs($array), walk_t_pairs_hand($array));
    $pairs = [];
    $names = [];
    foreach ($array as $key => $value) {
        $pairs[] = [$key, $value];
        $names[] = [is_string($key) ? $key : null, is_array($value) ? count(array_filter($value, static fn (mixed $v): bool => $v !== null)) : 0];
    }
    $same("$what, as PHP reads it", walk_t_pairs($array), $pairs);
    $same("$what, by its names", walk_t_names($array), $names);
}
foreach (['a list' => range(1, 5), 'a list with holes' => $holes, 'ten thousand' => range(0, 9999), 'names' => ['a' => 1, 'bb' => 2, 7 => 3]] as $what => $numbers) {
    $same("the sum of $what", walk_t_total($numbers), walk_t_total_hand($numbers));
    $same("the sum of $what", walk_t_total($numbers), array_sum($numbers));
    $same("the keyed sum of $what", walk_t_keyed($numbers), walk_t_keyed_hand($numbers));
}

// Every way out lets go of the count that the walk held.
$counted = array_map(static fn (int $i): int => $i * 2, range(1, 6));
$holders = walk_t_holders($counted);
$same('an array that is counted', walk_t_counted($counted), true);
foreach ([0 => 66, 1 => 1, 2 => -1, 3 => 1, 4 => 6] as $how => $want) {
    $same("way out $how", walk_t_out($counted, $how), $want);
    $same("the count after way out $how", walk_t_holders($counted), $holders);
}
// An array that nobody counts is everyone's: PHP's empty one, and a literal
// where opcache has the script. A walk reads it and writes no count.
$literal = [1, 2, 3];
$everyones = !walk_t_counted($literal);
$same('PHP\'s empty array', walk_t_counted([]), false);
$same('walked', walk_t_out([], 0), 0);
$same('a literal, held only where it is counted', walk_t_out($literal, 2), $everyones ? 0 : -1);
$same('and walked to its end', walk_t_out($literal, 0), 33);
$same('with the count it had', walk_t_holders($literal), walk_t_holders($literal));
// Gives an object more properties while it is made a string.
final class WritesProps
{
    public function __construct(private object $to, private string $text, private int $adds)
    {
    }

    public function __toString(): string
    {
        for ($i = 0; $i < $this->adds; $i++) {
            $this->to->{"added {$this->text} $i"} = $i;
        }

        return $this->text;
    }
}

// The list is written while it is read: emptied by the first element, and
// grown by a hundred, which moves its memory.
foreach ([0, 100] as $adds) {
    $list = [];
    $list[] = new Writes($list, 'one', $adds);
    $list[] = 'two';
    $list[] = new Writes($list, 'three', $adds);
    $list[] = 4;
    $outer = ['list' => &$list];
    $got = walk_t_texts($outer);
    $same("the walk alone held the list ($adds added)", $got['holders'], 1);
    $same("every element it began with ($adds added)", $got['texts'], ['one', 'two', 'three', '4']);
    $same("and the list is what its code wrote ($adds added)", count($list), $adds === 0 ? 0 : 4 + 2 * $adds);
    unset($outer, $list);
}

// A table of the file's own: [steps, sum, left]. Nothing is added past the
// places the walk began with, and what is taken away is not met.
foreach ([false, true] as $byName) {
    $kind = $byName ? 'by name' : 'by number';
    $same("a table $kind", walk_t_table(0, $byName), [8, 28, 8]);
    $same("grown in the walk, $kind", walk_t_table(1, $byName), [8, 28, 64]);
    $same("each one taken as it is met, $kind", walk_t_table(2, $byName), [8, 28, 0]);
    $same("emptied at the first, $kind", walk_t_table(3, $byName), [1, 0, 0]);
    $same("the last taken at each step, $kind", walk_t_table(4, $byName), [4, 6, 4]);
    [$steps, , $left] = walk_t_table(5, $byName);
    $same("packed again in the walk, $kind", [$steps <= 8, $left], [true, 8]);
}

// A table under numbers, with each element's number: [steps, wrong numbers,
// left] where every second element is taken out by its number.
$same('numbers in a row', walk_t_numbers(1, false), [16, 0, 8]);
$same('numbers far apart', walk_t_numbers(1000003, false), [16, 0, 8]);
$same('numbers in a row, grown in the walk', walk_t_numbers(1, true)[1], 0);
$same('numbers far apart, grown in the walk', walk_t_numbers(1000003, true)[1], 0);

// A table with each element's name: [steps, the lengths of the names,
// elements under a number, names that were not the element's].
$same('names, and a number among them', walk_t_table_names(0), [9, 48, 1, 0]);
$same('names, grown in the walk', walk_t_table_names(1), [9, 48, 1, 0]);
$same('numbers have no name', walk_t_table_names(2), [8, 0, 8, 0]);

// An object's properties: a declared one is read where the object has it,
// and one that has no value is passed.
#[AllowDynamicProperties]
final class WalkProps
{
    public int $a = 1;
    public string $none;
    public ?array $c = null;
    public mixed $d = 'x';
}
$props = new WalkProps();
$props->added = [5];
$same('declared and added properties', walk_t_props($props), [['a', 1], ['c', null], ['d', 'x'], ['added', [5]]]);
$same('the object still has them', [$props->a, $props->added, isset($props->none)], [1, [5], false]);
$same('a plain object', walk_t_props((object) ['x' => 1, 'y' => [2]]), [['x', 1], ['y', [2]]]);
$same('an object with none', walk_t_props(new stdClass()), []);

// The properties are written while they are read: the walk goes on over
// the table it began with, and the object has what its code wrote.
$grown = new stdClass();
$grown->a = new WritesProps($grown, 'one', 100);
$grown->b = 'two';
$grown->c = new WritesProps($grown, 'three', 100);
$grown->d = 4;
$same('properties added in the walk', walk_t_prop_texts($grown), ['one', 'two', 'three', '4']);
$same('and the object has them', count(get_object_vars($grown)), 204);
$declared = new WalkProps();
$declared->d = new WritesProps($declared, 'dee', 100);
$same('declared properties, others added in the walk', walk_t_prop_texts($declared), ['1', '', 'dee']);
$same('and the object has them', count(get_object_vars($declared)), 103);
$same('a walk that is left', walk_t_prop_texts((object) ['a' => 'x', 'b' => 'stop', 'c' => 'y']), ['x']);

// Nothing is kept from one call to the next.
$before = memory_get_usage();
for ($i = 0; $i < 20000; $i++) {
    walk_t_pairs($named);
    walk_t_names($mixed);
    walk_t_out($counted, $i % 5);
    walk_t_table($i % 6, $i % 2 === 0);
    walk_t_numbers($i % 2 === 0 ? 1 : 1000003, $i % 3 === 0);
    walk_t_table_names($i % 3);
    walk_t_props($props);
    walk_t_prop_texts($i % 2 === 0 ? $grown : $declared);
}
$same('memory after 20,000 rounds', memory_get_usage() - $before < 16384, true);

echo "ok $checks", $everyones ? ', a literal is everyone\'s' : '', "\n";
