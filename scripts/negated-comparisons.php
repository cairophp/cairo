<?php
/**
 * Lists what PHP files negate that opcache then turns round: a comparison by
 * order (<, <=, >, >=) under a `!` or in empty(), and `== false` and
 * `!= true`. One line each:
 *
 *   internal/core/php/context.php:212: !($timeout > 0)
 *
 * opcache's optimizer makes one comparison of a negated one: !($a < $b)
 * becomes $b <= $a (Zend/Optimizer/block_pass.c), and before PHP 8.5
 * `== false` and `!= true` become that negation first. NAN is neither more
 * nor less than anything, so for it the two differ: !(NAN > 0) is true and
 * NAN <= 0 is false. opcache is on in a server and off for a script of
 * `cairo php`, so such a line gives one answer there and another here.
 * test/negated_comparisons_test.go runs this over the runtime's PHP files
 * and fails on any line. Needs ext-tokenizer.
 *
 *   php scripts/negated-comparisons.php [file...]
 */

declare(strict_types=1);

const OPENS = ['(', '[', '{', T_CURLY_OPEN, T_DOLLAR_OPEN_CURLY_BRACES, T_ATTRIBUTE];
const CLOSES = [')', ']', '}'];
const BY_ORDER = ['<', '>', T_IS_SMALLER_OR_EQUAL, T_IS_GREATER_OR_EQUAL];
// What binds less than a comparison by order: with one of these outside every
// bracket, an expression is not one such comparison, and opcache leaves its
// negation as it is. These are the ones that conditions are written with; an
// expression with another one is listed, which costs a rewrite.
const LOOSER = [
    T_IS_EQUAL, T_IS_NOT_EQUAL, T_IS_IDENTICAL, T_IS_NOT_IDENTICAL, T_SPACESHIP,
    T_AMPERSAND_FOLLOWED_BY_VAR_OR_VARARG, T_AMPERSAND_NOT_FOLLOWED_BY_VAR_OR_VARARG, '^', '|',
    T_BOOLEAN_AND, T_BOOLEAN_OR, T_LOGICAL_AND, T_LOGICAL_XOR, T_LOGICAL_OR, T_COALESCE, '?', '=',
];

/**
 * @param list<PhpToken> $t
 * @return int where the bracket that opens at $open closes
 */
function closes(array $t, int $open): int
{
    $depth = 0;
    for ($i = $open, $n = count($t); $i < $n; $i++) {
        if ($t[$i]->is(OPENS)) {
            $depth++;
        } elseif ($t[$i]->is(CLOSES) && --$depth === 0) {
            return $i;
        }
    }
    return count($t) - 1;
}

/**
 * Whether the brackets at $open hold one comparison by order: such an
 * operator outside every bracket of the expression, and none that binds less.
 *
 * @param list<PhpToken> $t
 */
function byOrder(array $t, int $open): bool
{
    $close = closes($t, $open);
    while ($t[$open + 1]->is('(') && closes($t, $open + 1) === $close - 1) {
        $open++;   // ((...)) is (...)
        $close--;
    }
    $found = false;
    for ($i = $open + 1; $i < $close; $i++) {
        if ($t[$i]->is(OPENS)) {
            $i = closes($t, $i);
        } elseif ($t[$i]->is(LOOSER)) {
            return false;
        } elseif ($t[$i]->is(BY_ORDER)) {
            $found = true;
        }
    }
    return $found;
}

/** @return list<string> a line for each such negation in $file, which the lines call $name */
function negated(string $file, string $name): array
{
    $code = (string) file_get_contents($file);
    $t = array_values(array_filter(PhpToken::tokenize($code), static fn (PhpToken $token): bool => !$token->isIgnorable()));
    $lines = [];
    foreach ($t as $i => $token) {
        $ends = [];   // the last token of each negation that begins or turns on this one
        if ($token->is(['!', T_EMPTY])) {
            $open = $i + 1;
            while ($t[$open]->is(T_BOOL_CAST)) {
                $open++;   // !(bool) ($a < $b) is !($a < $b)
            }
            if ($t[$open]->is('(') && byOrder($t, $open)) {
                $ends[] = [$i, closes($t, $open)];
            }
        } elseif ($token->is([T_IS_EQUAL, T_IS_NOT_EQUAL])) {
            foreach ([$i - 1, $i + 1] as $side) {
                if (strtolower(ltrim($t[$side]->text, '\\')) === ($token->is(T_IS_EQUAL) ? 'false' : 'true')) {
                    $ends[] = [min($i, $side), max($i, $side)];
                }
            }
        }
        foreach ($ends as [$from, $to]) {
            $text = substr($code, $t[$from]->pos, $t[$to]->pos + strlen($t[$to]->text) - $t[$from]->pos);
            $lines[] = "$name:{$token->line}: " . preg_replace('/\s+/', ' ', $text) . "\n";
        }
    }
    return $lines;
}

$root = dirname(__DIR__);
$files = array_slice($argv, 1) ?: [...(glob("$root/internal/core/php/*.php") ?: []), ...(glob("$root/php/*.php") ?: [])];
foreach ($files as $file) {
    echo implode('', negated($file, str_starts_with($file, "$root/") ? substr($file, strlen($root) + 1) : $file));
}
