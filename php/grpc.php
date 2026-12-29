<?php
/**
 * The gRPC server on the PHP side: Cairo\Grpc\Server declares it; with
 * the status codes, the exception that carries one and the server's end of a
 * stream.
 */

declare(strict_types=1);

namespace Cairo\Grpc {

    use Cairo\App;

    #[\Cairo\Internal\Copied]
    final class Server
    {
        use \Cairo\Configured;

        private readonly App $app;
        private readonly string $listen;

        /**
         * Listens and serves: returns once the server has stopped, its last
         * requests answered. For a program that `cairo run` runs: in the file
         * itself, or in a task beside others (`go(fn () => $server->serve())`).
         * The first serve() of the file starts the threads that answer, so
         * every server is made before it, with its routes or services.
         */
        public function serve(): void
        {
            \Cairo\Internal\Main::serve('grpc', $this);
        }

        /**
         * Stops the server: it takes no more connections, answers the
         * requests that it has, for as long as `--grace` allows, and then
         * its serve() returns. Returns at that moment too, or sooner under
         * `$ctx->withTimeout()`, which ends the wait and not the stop. For
         * the program and its tasks, as serve() is.
         */
        public function shutdown(): void
        {
            \Cairo\Internal\Main::shutdown('grpc', $this);
        }

        /** What cairo.yml may set of a gRPC server (config.File.Declaration in Go). */
        private const CONFIGURABLE = ['tls'];

        /** @var list<string> */
        private array $protos = [];
        /** @var array<string, array{id: int, name: string, descriptors?: string}> by name */
        private array $services = [];
        private float $maxDuration = 0;
        private bool $reflection = false;
        /** @var list<\Cairo\Middleware> */
        private array $middleware = [];
        /** @var ?array{cert:string,key:string} */
        private ?array $tls = null;

        /** Add Go-side middleware: requestId(), accessLog(), timeout(); see Cairo\Middleware. */
        public function use(\Cairo\Middleware $middleware): static
        {
            $this->middleware[] = $middleware;
            return $this;
        }

        /**
         * A server of a program (`cairo run`) that listens on $listen, such
         * as ':9000', or with no $listen on the address of cairo.yml's first
         * gRPC server. serve() starts it.
         *
         * @param ?App $app @internal the App that makes it
         * @param list<array{0: string, 1: list<mixed>, 2: string}> $calls @internal what cairo.yml sets of this server
         */
        public function __construct(?string $listen = null, ?App $app = null, array $calls = [])
        {
            if ($app === null) {
                [$app, $listen, $calls] = \Cairo\Internal\Main::server('grpc', $this, $listen);
            }
            $this->app = $app;
            $this->listen = $listen;
            $this->configure($calls);
        }

        /**
         * A .proto file, for services that are registered by their names. Go
         * compiles it at startup. A service with a generated interface needs
         * none.
         */
        public function proto(string $file): static
        {
            $this->protos[] = $file;
            return $this;
        }

        /**
         * Serve a service. With the interface that `cairo gen` wrote, the
         * class that implements it is enough, and no .proto file is needed at
         * run time:
         *
         *     $grpc->service(Orders::class)->service(new Stock($pool));
         *
         * A class that implements two of these interfaces is registered once
         * for each: service(OrdersInterface::class, Shop::class). Without
         * generated code, name the .proto file and the service:
         * proto('orders.proto')->service('orders.Orders', Orders::class). Each
         * method is then called with, and returns, protojson arrays.
         *
         * @param object|string $name the handler alone; or, with $handler, the generated interface of
         *        its service or the service's full name in the .proto file ('orders.Orders')
         * @param object|class-string|null $handler an object, or a class that is made once per thread
         */
        public function service(object|string $name, object|string|null $handler = null): static
        {
            [$name, $handler, $proto] = \Cairo\Internal\GrpcServices::declared($name, $handler);
            if (isset($this->services[$name])) {
                throw new \LogicException("The gRPC service $name is registered twice on the server $this->listen");
            }
            $this->services[$name] = ['id' => $this->app->register($handler, $name), 'name' => $name]
                + ($proto !== null ? ['descriptors' => $proto::DESCRIPTORS] : []);
            return $this;
        }

        /** Upper bound in seconds for any call, applied when the client sets a later or no deadline. */
        public function maxDuration(float $seconds): static
        {
            $this->maxDuration = $seconds;
            return $this;
        }

        /**
         * Answer server reflection (grpc.reflection.v1 and v1alpha), which
         * tools like grpcurl use to call a server without its .proto files.
         * It tells every client that reaches the port the services and
         * messages of the app, so it is off unless asked for.
         */
        public function reflection(bool $on = true): static
        {
            $this->reflection = $on;
            return $this;
        }

        /**
         * Serve gRPC over TLS with the certificate in $certFile (PEM: the
         * certificate, then its chain) and the private key in $keyFile. The
         * files are read again when they change.
         */
        public function tls(string $certFile, string $keyFile): static
        {
            $this->own(__FUNCTION__);
            $this->tls = ['cert' => $certFile, 'key' => $keyFile];
            return $this;
        }

        /** @internal */
        public function spec(): array
        {
            return [
                'listen' => $this->listen,
                'protos' => $this->protos,
                'max_duration' => $this->maxDuration,
                'reflection' => $this->reflection,
                'services' => array_values($this->services),
                'middleware' => array_map(static fn ($m) => $m->spec(), $this->middleware),
                'tls' => $this->tls,
            ];
        }
    }

    /** gRPC status codes. */
    final class Code
    {
        public const OK = 0;
        public const CANCELLED = 1;
        public const UNKNOWN = 2;
        public const INVALID_ARGUMENT = 3;
        public const DEADLINE_EXCEEDED = 4;
        public const NOT_FOUND = 5;
        public const ALREADY_EXISTS = 6;
        public const PERMISSION_DENIED = 7;
        public const RESOURCE_EXHAUSTED = 8;
        public const FAILED_PRECONDITION = 9;
        public const ABORTED = 10;
        public const OUT_OF_RANGE = 11;
        public const UNIMPLEMENTED = 12;
        public const INTERNAL = 13;
        public const UNAVAILABLE = 14;
        public const DATA_LOSS = 15;
        public const UNAUTHENTICATED = 16;
    }

    /** Throw from a handler to return a gRPC status to the client. */
    class Exception extends \RuntimeException
    {
        public function __construct(int $code, string $message = '', ?\Throwable $previous = null)
        {
            parent::__construct($message, $code, $previous);
        }
    }

    /**
     * The status of a call or a stream that Cairo\Grpc\Client made: thrown
     * where the call was made. It is a Cairo\Grpc\Exception, but not a status
     * for the caller of the handler that made the call: its text is the other
     * server's, or names it (an address, a certificate's file). Left uncaught
     * in a gRPC handler it ends the call with INTERNAL, as any exception that
     * is not a status does, and goes to the log. To hand a status on, catch it
     * and throw a Cairo\Grpc\Exception with what the caller may read.
     */
    final class ClientException extends Exception
    {
    }

    /**
     * The stream of a streaming method being served. recv() returns the
     * client's next message (a generated object when the service implements
     * a generated interface, else a protojson array), or null once the client
     * has finished; send() sends one reply. Generated interfaces type it as
     * ServerStream<Request, Reply>.
     *
     * @template TRequest
     * @template TReply
     * @implements \IteratorAggregate<int, TRequest>
     */
    final class ServerStream implements \IteratorAggregate
    {
        /** @var list<mixed> messages that Go read ahead of recv() */
        private array $ahead = [];

        /** @internal */
        public function __construct(private readonly int $id, private readonly ?string $class = null)
        {
        }

        /** @return TRequest|null */
        public function recv(): mixed
        {
            if ($this->ahead === []) {
                // One operation brings all that has arrived. Another task may
                // have brought some while this one waited.
                array_push($this->ahead, ...Stream::call('grpc.server.recv', ['id' => $this->id])['messages'] ?? []);
                if ($this->ahead === []) {
                    return null;
                }
            }
            return Stream::decode(array_shift($this->ahead), $this->class);
        }

        /** @param TReply $message */
        public function send(mixed $message): void
        {
            // Queued by one call into Go, without a fiber switch, while the
            // reply queue has room; a full queue waits in a Go operation.
            $message = Stream::encode($message);
            $queued = \cairo_grpc_send($this->id, $message);
            if (is_array($queued)) {
                throw new Exception($queued[0], $queued[1]);
            }
            if (!$queued) {
                Stream::call('grpc.server.send', ['id' => $this->id, 'message' => $message]);
            }
        }

        /** @return \Generator<int, TRequest> */
        public function getIterator(): \Generator
        {
            while (($m = $this->recv()) !== null) {
                yield $m;
            }
        }
    }
}
