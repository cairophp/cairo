<?php

// a.php and b.php have the same names for different code, as two scripts of
// one site do.

require_once 'lib/counted.php';
require_once 'lib/counted.php';

const PAGE = 'a';
define('PAGE_' . PAGE, 'defined by a');

function page(): string
{
    static $calls = 0;
    return 'a' . ++$calls;
}

class Page
{
    public static int $made = 0;
    public const NAME = 'a';

    public function __construct(public string $n)
    {
        self::$made++;
    }
}

$n = $_GET['n'];
$page = new Page($n);
page();
counted();
usleep(random_int(500, 8000));
$page = new Page($page->n);
echo implode(' ', [
    PAGE, page(), Page::NAME, Page::$made, $page->n, $GLOBALS['n'], counted(),
    count(get_included_files()) - count(array_filter(get_included_files(), fn ($f) => !str_contains($f, '/site/'))),
    defined('PAGE_a') ? 'a' : '', defined('PAGE_b') ? 'b' : '', basename(getcwd()),
]), "\n";
