<?php

// What extensions keep once for a thread is each script's own: it starts as
// on a fresh thread, and what a script sets is there after it waited.

error_reporting(E_ALL & ~E_DEPRECATED);   // PHP 8.6 deprecates mb_ereg()'s functions
$n = (int) $_GET['n'];
$odd = $n % 2 === 1;
$encoding = ['ISO-8859-1', 'EUC-JP', 'SJIS'][$n % 3];
$now = static fn (): array => [
    mb_internal_encoding(), mb_detect_order(), mb_substitute_character(), mb_http_output(), mb_language(),
    mb_regex_encoding(), mb_regex_set_options(), extension_loaded('bcmath') ? bcscale() : 0,
    libxml_use_internal_errors(), count(libxml_get_errors()), libxml_get_external_entity_loader() === null,
    ini_get('mbstring.substitute_character'),
];
$lastHeaders = function_exists('http_get_last_response_headers') ? http_get_last_response_headers(...) : static fn () => null;
$first = [$now(), $lastHeaders()];

mb_internal_encoding($encoding);
mb_detect_order([$encoding, 'ASCII']);
mb_substitute_character(60 + $n % 9);
mb_http_output($encoding);
mb_language($odd ? 'ja' : 'uni');
mb_regex_encoding($encoding);
mb_regex_set_options($odd ? 'ip' : 'mz');
mb_ereg_search_init(str_repeat("a$n ", 3), '[0-9]+');
mb_ereg_search();
libxml_use_internal_errors($odd);
if ($odd) {
    simplexml_load_string('<a');
}
libxml_set_external_entity_loader($n % 3 > 0 ? static fn () => null : null);
libxml_set_streams_context(stream_context_create(['http' => ['user_agent' => "script $n"]]));
$mysqli = extension_loaded('mysqli');   // a PHP built by hand can be without it
if ($mysqli) {
    mysqli_report($odd ? MYSQLI_REPORT_OFF : MYSQLI_REPORT_ERROR | MYSQLI_REPORT_STRICT);
}
mt_srand($n);
$drawn = [mt_rand(), mt_rand()];
mt_srand($n);
$again = [mt_rand()];
output_add_rewrite_var("added$n", (string) $n);
$loaded = @file_get_contents("http://{$_SERVER['HTTP_HOST']}/echoed?n=$n");
$headers = $lastHeaders();

$set = $now();
usleep(random_int(500, 8000));
$again[] = mt_rand();
try {
    $connected = $mysqli && @mysqli_connect('127.0.0.1', 'nobody', 'none', '', 1) === false ? 'false' : 'connected';
} catch (mysqli_sql_exception) {
    $connected = 'throws';
}
echo json_encode([
    $first,
    $set === $now(),
    $drawn === $again,
    !$mysqli || $connected === ($odd ? 'false' : 'throws'),
    mb_ereg_search_getpos() === strlen("a$n"),
    $loaded === "echoed $n" && ($headers === null || ($headers === $lastHeaders() && in_array("X-Echoed: $n", $headers, true))),
]), '<form></form>';
