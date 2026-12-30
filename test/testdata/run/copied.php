<?php

// Values and settings that take a second look to have on another thread.

declare(strict_types=1);

namespace Diary;

use Cairo\Http\Response;
use Cairo\Http\Server;

/** Declares what is not there until it runs. */
function declareMore(): void
{
    final class Inside
    {
        public string $name = 'inside';
    }

    function made(): string
    {
        return 'made';
    }
}

final class Reversed extends \php_user_filter
{
    public function filter($in, $out, &$consumed, bool $closing): int
    {
        while ($bucket = stream_bucket_make_writeable($in)) {
            $bucket->data = strrev($bucket->data);
            $consumed += $bucket->datalen;
            stream_bucket_append($out, $bucket);
        }
        return PSFS_PASS_ON;
    }
}

final class Notes
{
    public mixed $context;
    private bool $read = false;

    public function stream_open(): bool
    {
        return true;
    }

    public function stream_read(int $count): string
    {
        [$text, $this->read] = [$this->read ? '' : 'a note', true];
        return $text;
    }

    public function stream_eof(): bool
    {
        return $this->read;
    }

    /** @return array<string, int> */
    public function stream_stat(): array
    {
        return [];
    }
}

declareMore();
$inside = new Inside();
$days = new \DatePeriod(new \DateTimeImmutable('2026-01-01'), new \DateInterval('P1D'), 3);

stream_wrapper_register('notes', Notes::class);
stream_filter_register('reversed', Reversed::class);
stream_context_set_default(['http' => ['timeout' => 3.5]]);
libxml_use_internal_errors(true);
libxml_set_external_entity_loader(static fn () => null);
mb_internal_encoding('ISO-8859-1');
mb_substitute_character(0x3013);
if (class_exists('mysqli_driver')) {
    mysqli_report(MYSQLI_REPORT_OFF);
}

$http = new Server((string) getenv('CAIRO_HTTP'));
$http->get('/', function () use ($inside, $days): Response {
    $file = fopen('php://memory', 'r+');
    fwrite($file, 'cba');
    rewind($file);
    stream_filter_append($file, 'reversed', STREAM_FILTER_READ);
    return Response::json([
        'inside' => $inside->name . ' ' . made(),
        'days' => iterator_count($days) . ' from ' . $days->getStartDate()->format('Y-m-d'),
        'wrapper' => file_get_contents('notes://today'),
        'filter' => stream_get_contents($file),
        'default' => stream_context_get_options(stream_context_get_default()),
        'xml errors' => libxml_use_internal_errors(),
        'entities' => is_callable(libxml_get_external_entity_loader()),
        'mbstring' => mb_internal_encoding() . ' ' . mb_substitute_character(),
        'mysqli' => class_exists('mysqli_driver') ? (new \mysqli_driver())->report_mode : 0,
    ]);
});
$http->serve();
