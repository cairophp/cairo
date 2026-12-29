<?php

// For TestGRPCKnownTypes: a service whose methods take and return
// google.protobuf types (codegen/testdata/known.proto), written against the
// interface that cairo gen makes of it (in CAIRO_GEN), and two services from
// files of one name. Each route calls this server's own services.

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Grpc\Client;
use Cairo\Grpc\ServerStream;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Known\V1\KnownClient;
use Known\V1\KnownInterface;

require getenv('CAIRO_GEN') . '/autoload.php';

const KNOWN_PROTO = __DIR__ . '/../../../codegen/testdata/known.proto';
const SHOPS = [__DIR__ . '/eu/shop.proto', __DIR__ . '/us/shop.proto'];

final class Known implements KnownInterface
{
    public function Store(array $request, Context $ctx): array
    {
        return $request;
    }

    public function Name(mixed $request, Context $ctx): mixed
    {
        return is_string($request) ? strtoupper($request) : null;
    }

    public function Later(mixed $request, Context $ctx): mixed
    {
        return $request === '90s' ? '2026-12-28T10:01:30Z' : null;
    }

    public function Ping(array $request, Context $ctx): array
    {
        return $request;
    }

    public function Names(ServerStream $stream, Context $ctx): void
    {
        foreach ($stream as $name) {
            $stream->send("hi $name");
        }
    }
}

final class Shop
{
    /**
     * @param array<string, mixed> $request
     * @return array<string, mixed>
     */
    public function Find(array $request, Context $ctx): array
    {
        return $request;
    }
}

$grpc = (string) getenv('CAIRO_GRPC');
$app = new App();
$app->grpc($grpc)
    ->proto(KNOWN_PROTO)
    ->proto(SHOPS[0])
    ->proto(SHOPS[1])
    ->service('known.v1.Known', Known::class)
    ->service('eu.Shop', Shop::class)
    ->service('us.Shop', Shop::class);
$http = $app->http(getenv('CAIRO_HTTP') ?: '127.0.0.1:8080');

$http->get('/generated', function (Request $req) use ($grpc): Response {
    $client = new KnownClient($grpc);
    $names = $client->Names();
    $names->send('a');
    $names->send('b');
    $names->closeSend();
    return Response::json([
        'store' => [
            $client->Store(['a' => 1.5, 'list' => [], 'in' => ['x' => null]]),
            $client->Store([]),
            $client->Store(['zero', 'one']),
        ],
        'name' => [$client->Name('cairo'), $client->Name('')],
        'later' => $client->Later('90s'),
        'ping' => $client->Ping([]),
        'names' => iterator_to_array($names, false),
    ]);
});

$http->get('/generic', function (Request $req) use ($grpc): Response {
    $client = new Client($grpc, ['protos' => [KNOWN_PROTO, ...SHOPS]]);
    return Response::json([
        'name' => $client->invoke('/known.v1.Known/Name', 'cairo')->message,
        'eu' => $client->call('/eu.Shop/Find', ['sku' => 'x-1']),
        'us' => $client->call('/us.Shop/Find', ['number' => 7]),
    ]);
});

return $app;
