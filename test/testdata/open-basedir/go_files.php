<?php

// The files that Cairo's own API names, under the open_basedir of
// test/go_files_test.go, which lists this directory and one more. The
// question: "how" a file is used (Cairo\Net\listen(), a call or a stream of
// a Cairo\Grpc\Client to "addr", where nobody listens), the "options" that
// name files, the directory "dir" to be in while the listener or the client
// is made, and "swap": a link, where it leads while the client is made and
// where it leads when the client is used. The answer: "listening", or what was thrown and its code
// or kind.

declare(strict_types=1);

use Cairo\Grpc;
use Cairo\Net;

return static function (array $q): array {
    $before = getcwd();
    if (isset($q['dir'])) {
        chdir($q['dir']);
    }
    $lead = static function (string $to) use ($q): void {
        @unlink($q['swap']['link']);
        symlink($to, $q['swap']['link']);
    };
    try {
        if (isset($q['swap'])) {
            $lead($q['swap']['from']);
        }
        try {
            $made = $q['how'] === 'listen'
                ? Net\listen('tls', '127.0.0.1:0', $q['options'])
                : new Grpc\Client($q['addr'], $q['options']);
        } finally {
            chdir($before);
        }
        if (isset($q['swap'])) {
            $lead($q['swap']['to']);
        }
        if ($made instanceof Grpc\Client) {
            $method = '/helloworld.Greeter/SayHello';
            $q['how'] === 'call' ? $made->call($method, ['name' => 'Cairo']) : $made->serverStream($method, [])->recv();
            return ['answer' => 'called'];
        }
        $made->close();
        return ['answer' => 'listening'];
    } catch (Net\NetException $e) {
        return ['thrown' => $e->getMessage(), 'as' => 'net ' . $e->kind];
    } catch (Grpc\ClientException $e) {
        return ['thrown' => $e->getMessage(), 'as' => 'grpc ' . $e->getCode()];
    }
};
