<?php
/**
 * Lists the functions that PHP files call and do not declare themselves,
 * each with who calls it: the class the call is in, or the file where it is
 * in none. One line each, sorted, the name as PHP's function table has it:
 *
 *   json_encode	Cairo\Cache, Cairo\Http\Response
 *
 * With no file it lists the runtime's PHP files, which is
 * internal/sapi/php_calls.txt (`make stubs`). PHP takes a function that
 * php.ini lists in disable_functions away before any PHP code runs, Cairo's
 * own included, and a line of the runtime that calls it then ends with "Call
 * to undefined function": a server reads that file as it starts and names
 * what php.ini took (internal/sapi/disabled_calls.go), and
 * test/php_calls_test.go holds the runtime to none of the names that guides
 * for a hardened php.ini list.
 *
 * A call is a name before a bracket (`chmod(...)` too), the name of a
 * `use function`, and a string given where a function of PHP's takes a
 * callable (`array_map('strval', $list)`: PHP says which of its parameters
 * do, so the name in `function_exists('chmod')` is no call; only the
 * extensions that every PHP has are asked, so the list is the same on every
 * machine). A function called by a name in a variable is not seen. Needs
 * ext-tokenizer.
 *
 *   php scripts/php-calls.php [file...]
 */

declare(strict_types=1);

// After one of these a name before a bracket is a method's, a declaration's,
// a class's or an attribute's.
const NOT_A_CALL = [T_OBJECT_OPERATOR, T_NULLSAFE_OBJECT_OPERATOR, T_DOUBLE_COLON, T_FUNCTION, T_NEW];
const A_NAME = [T_STRING, T_NAME_QUALIFIED, T_NAME_FULLY_QUALIFIED];
// The extensions that every PHP has. A function of another one is there on
// some machines only, and what it takes would change the list with the machine.
const ALWAYS_THERE = ['Core', 'standard', 'SPL', 'pcre'];
const OPENS = ['(' => ')', '[' => ']', '{' => '}', '#[' => ']', '{$' => '}', '${' => '}'];

/** Whether $token is a bracket or a comma of the code, and not text of a string that reads like one. */
function punctuation(PhpToken $token): bool
{
    return $token->id < 256 || $token->is([T_ATTRIBUTE, T_CURLY_OPEN, T_DOLLAR_OPEN_CURLY_BRACES]);
}

/** @return list<PhpToken> the tokens of $file that are code */
function code(string $file): array
{
    return array_values(array_filter(
        PhpToken::tokenize((string) file_get_contents($file)),
        static fn (PhpToken $token): bool => !$token->isIgnorable(),
    ));
}

/**
 * Walks the tokens of a file and tells $see of each one with where it is:
 * its namespace, the class it is in ('' in none), and the bracket it is in:
 * the call whose argument it is (the name before the bracket and the
 * argument's number), 'attribute' in a list of attributes, or null.
 *
 * @param list<PhpToken> $t
 * @param callable(int, string, string, array{string, int}|string|null): void $see
 */
function walk(array $t, callable $see): void
{
    $namespace = $class = '';
    $named = null;      // a class's name, until its body opens
    $open = [];         // what is open: [closing bracket, the class to go back to or null, what $see is told]
    foreach ($t as $i => $token) {
        $after = $t[$i + 1] ?? null;
        $top = $open[count($open) - 1] ?? null;
        $see($i, $namespace, $class, $top[2] ?? null);
        if ($token->is(T_NAMESPACE) && $after?->is([T_STRING, T_NAME_QUALIFIED])) {
            $namespace = $after->text;
        } elseif ($token->is([T_CLASS, T_TRAIT, T_INTERFACE, T_ENUM]) && $after?->is(T_STRING) && !($t[$i - 1] ?? null)?->is(T_DOUBLE_COLON)) {
            $named = $after->text;
        } elseif (!punctuation($token)) {
            continue;
        } elseif (isset(OPENS[$token->text])) {
            $body = $token->text === '{' && $named !== null;
            $before = $t[$i - 1] ?? null;
            $call = $token->text === '(' && $before?->is(A_NAME) ? [$before->text, 0] : null;
            $open[] = [OPENS[$token->text], $body ? $class : null, $token->is(T_ATTRIBUTE) ? 'attribute' : $call];
            if ($body) {
                [$class, $named] = [$named, null];
            }
        } elseif ($top !== null && $token->text === $top[0]) {
            $class = $top[1] ?? $class;
            array_pop($open);
        } elseif ($token->text === ',' && is_array($top[2] ?? null)) {
            $open[count($open) - 1][2][1]++;
        }
    }
}

/**
 * Whether the name at $i before a bracket is no function's: a method's, a
 * class's, or the one a declaration gives (`function &rows()` too).
 *
 * @param list<PhpToken> $t
 */
function declares(array $t, int $i): bool
{
    $before = $t[$i - 1] ?? null;
    return $before?->is(NOT_A_CALL) || ($before?->text === '&' && ($t[$i - 2] ?? null)?->is(T_FUNCTION));
}

/** The name PHP's function table has for $name, written in $namespace. */
function qualified(PhpToken $name, string $namespace): string
{
    $relative = $name->is(T_NAME_QUALIFIED) && $namespace !== '' ? $namespace . '\\' : '';
    return strtolower($relative . ltrim($name->text, '\\'));
}

/** Whether a function of PHP's named $function takes a callable as its argument $number. */
function takesCallable(string $function, int $number): bool
{
    $function = ltrim($function, '\\');
    if (!function_exists($function) || !in_array(($reflection = new ReflectionFunction($function))->getExtensionName(), ALWAYS_THERE, true)) {
        return false;
    }
    $parameters = $reflection->getParameters();
    $parameter = $parameters[$number] ?? ($reflection->isVariadic() ? end($parameters) : null);
    $type = $parameter ? $parameter->getType() : null;
    $types = $type instanceof ReflectionUnionType ? $type->getTypes() : [$type];
    return in_array('callable', array_map(static fn ($one): string => $one instanceof ReflectionNamedType ? $one->getName() : '', $types), true);
}

/**
 * @param array<string, list<PhpToken>> $files  the tokens of each file by the name the lines call it
 * @return array<string, true> the functions the files declare, as PHP's function table names them
 */
function declared(array $files): array
{
    $declared = [];
    foreach ($files as $t) {
        walk($t, static function (int $i, string $namespace, string $class) use ($t, &$declared): void {
            $names = ($t[$i - 1] ?? null)?->is(T_FUNCTION) || (($t[$i - 1] ?? null)?->text === '&' && ($t[$i - 2] ?? null)?->is(T_FUNCTION));
            if ($class === '' && $t[$i]->is(T_STRING) && $names && ($t[$i + 1] ?? null)?->is('(')) {
                $declared[strtolower(ltrim($namespace . '\\' . $t[$i]->text, '\\'))] = true;
            }
        });
    }
    return $declared;
}

/**
 * @param list<PhpToken> $t
 * @param array<string, true> $declared
 * @return array<string, array<string, true>> who calls each function that $t calls and nobody declared
 */
function calls(array $t, string $file, array $declared): array
{
    $calls = [];
    $imported = [];     // the functions of `use function`, by the name the file calls each
    walk($t, static function (int $i, string $namespace, string $class, array|string|null $in) use ($t, $file, $declared, &$calls, &$imported): void {
        [$before, $token, $after] = [$t[$i - 1] ?? null, $t[$i], $t[$i + 1] ?? null];
        $function = null;
        if ($token->is(T_CONSTANT_ENCAPSED_STRING)) {
            $alone = $before?->is(['(', ',']) && $after?->is([')', ',']);
            if ($alone && is_array($in) && takesCallable($in[0], $in[1])) {
                $function = strtolower(ltrim(stripslashes(substr($token->text, 1, -1)), '\\'));
            }
        } elseif ($token->is(A_NAME) && $before?->is(T_FUNCTION) && ($t[$i - 2] ?? null)?->is(T_USE)) {
            $function = strtolower(ltrim($token->text, '\\'));
            $as = $after?->is(T_AS) ? $t[$i + 2]->text : substr(strrchr('\\' . $function, '\\'), 1);
            $imported[strtolower($as)] = $function;
        } elseif ($token->is(A_NAME) && $after?->is('(') && $in !== 'attribute' && !declares($t, $i)) {
            $function = qualified($token, $namespace);
            if ($token->is(T_STRING)) {
                $own = strtolower(ltrim($namespace . '\\' . $token->text, '\\'));
                $function = $imported[$function] ?? (isset($declared[$own]) ? $own : $function);
            }
        }
        if ($function !== null && !isset($declared[$function])) {
            $calls[$function][$class !== '' ? ltrim($namespace . '\\' . $class, '\\') : $file] = true;
        }
    });
    return $calls;
}

$root = dirname(__DIR__);
$given = array_slice($argv, 1) ?: [...(glob("$root/internal/core/php/*.php") ?: []), ...(glob("$root/php/*.php") ?: [])];
$files = [];
foreach ($given as $file) {
    $files[str_starts_with($file, "$root/") ? substr($file, strlen($root) + 1) : $file] = code($file);
}
$declared = declared($files);
$calls = [];
foreach ($files as $file => $t) {
    $calls = array_merge_recursive($calls, calls($t, (string) $file, $declared));
}
ksort($calls, SORT_STRING);
foreach ($calls as $function => $by) {
    $by = array_keys($by);
    sort($by, SORT_STRING);
    echo $function, "\t", implode(', ', $by), "\n";
}
