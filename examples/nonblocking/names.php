<?php

// What PHP's resolver functions say of this machine's own name and
// address. The time a record may be kept changes from one answer to the
// next, so it is left out.

declare(strict_types=1);

$records = @dns_get_record('localhost', DNS_A) ?: [];

return [
    'name' => gethostbyaddr('127.0.0.1'),
    'has_a' => @checkdnsrr('localhost', 'A'),
    'has_mx' => @getmxrr('localhost', $hosts),
    'records' => array_map(static fn (array $record): array => array_diff_key($record, ['ttl' => 0]), $records),
];
