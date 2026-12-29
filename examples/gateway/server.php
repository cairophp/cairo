<?php

// A gRPC service in front of another: each call asks the Greeter that
// BACKEND names, and the gateway decides what its own caller learns.
//
//     BACKEND=localhost:9000 CAIRO_GRPC=:9001 cairo run server.php
//
// What a call to the backend ends with is the backend's status, a
// Cairo\Grpc\ClientException: its text is the backend's, or names the
// backend (its address, when it cannot be reached). Left uncaught it ends
// the call being served with INTERNAL and goes to the log. A status for the
// caller is one the handler throws itself.

declare(strict_types=1);

use Cairo\Context;
use Cairo\Grpc;
use Cairo\Grpc\ClientException;
use Cairo\Grpc\Code;
use Cairo\Grpc\Exception as GrpcException;
use Cairo\Grpc\ServerStream;
use Cairo\Http\Server;
use Helloworld\CountRequest;
use Helloworld\GreeterClient;
use Helloworld\HelloReply;
use Helloworld\HelloRequest;

use function Cairo\go;

require __DIR__ . '/../greeter/gen/autoload.php';

final class Gateway
{
    private GreeterClient $backend;

    public function __construct()
    {
        $this->backend = new GreeterClient((string) getenv('BACKEND'), ['timeout' => 5]);
    }

    public function SayHello(HelloRequest $request, Context $ctx): HelloReply
    {
        try {
            return $this->backend->SayHello($request);
        } catch (ClientException $e) {
            if ($e->getCode() === Code::NOT_FOUND) {
                throw new GrpcException(Code::NOT_FOUND, "nobody is called {$request->name}");
            }
            throw $e;   // INTERNAL for the caller, the backend's words for the log
        }
    }

    /** Hands each reply of the backend's stream on as it comes. */
    public function CountUp(CountRequest $request, ServerStream $stream, Context $ctx): void
    {
        foreach ($this->backend->CountUp($request) as $reply) {
            $stream->send($reply);
        }
    }
}

$grpc = new Grpc\Server(getenv('CAIRO_GRPC') ?: ':9001');
$grpc->proto(__DIR__ . '/../greeter/proto/helloworld.proto')
    ->service('helloworld.Greeter', Gateway::class);

// The calls by method and status code, for Prometheus.
$ops = new Server(getenv('CAIRO_OPS') ?: '127.0.0.1:9100');
$ops->metrics();

go(fn () => $ops->serve());
$grpc->serve();
