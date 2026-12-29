<?php

// Classes that implement interfaces of listed extensions, declared in a
// request: PHP asks the interface about each class as it links it.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;

$app = new App();
$app->nonBlocking(['json', 'session']);
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/json', fn (): Response => Response::text(json_encode(new class () implements JsonSerializable {
    public function jsonSerialize(): string
    {
        return 'mine';
    }
})));

$http->get('/session', fn (): Response => Response::text((new class () implements SessionHandlerInterface {
    public function open(string $path, string $name): bool
    {
        return true;
    }

    public function close(): bool
    {
        return true;
    }

    public function read(string $id): string|false
    {
        return "read {$id}";
    }

    public function write(string $id, string $data): bool
    {
        return true;
    }

    public function destroy(string $id): bool
    {
        return true;
    }

    public function gc(int $max_lifetime): int|false
    {
        return 0;
    }
})->read('a')));

return $app;
