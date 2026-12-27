<?php

// A gRPC client with TLS files: the route says who the server took the
// client for (the server of test/grpc_client_files_test.go answers with the
// name on the client's certificate), or the code the call failed with.

declare(strict_types=1);

use Cairo\App;
use Cairo\Grpc\Client;
use Cairo\Grpc\ClientException;
use Cairo\Http\Request;
use Cairo\Http\Response;

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: '127.0.0.1:8080');

$http->get('/hello', function (Request $req): Response {
    $client = new Client((string) $req->query('target'), [
        'protos' => [__DIR__ . '/../../../examples/greeter/proto/helloworld.proto'],
        'tls' => [
            'cafile' => (string) $req->query('cafile'),
            'cert' => (string) $req->query('cert'),
            'key' => (string) $req->query('key'),
        ],
        'timeout' => 5,
    ]);
    try {
        return Response::text($client->call('/helloworld.Greeter/SayHello', ['name' => 'Cairo'])['message']);
    } catch (ClientException $e) {
        return Response::text('failed with ' . $e->getCode());
    }
});

return $app;
