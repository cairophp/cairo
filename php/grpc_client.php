<?php
/**
 * Cairo\Grpc\Client: a gRPC client whose calls and streams wait in Go.
 */

declare(strict_types=1);

namespace Cairo\Grpc {

    /**
     * A gRPC client over grpc-go, for unary calls. Messages are protojson
     * arrays (or generated message objects); Go encodes them with the
     * descriptors of the given .proto files. `cairo gen` also writes a typed
     * client per service (GreeterClient) that carries its descriptors.
     *
     *     $client = new Client('localhost:9000', ['protos' => [__DIR__ . '/greeter.proto']]);
     *     $reply = $client->call('/helloworld.Greeter/SayHello', ['name' => 'Cairo']);
     *
     * In a request handler or async() task only the fiber waits, and the
     * request's deadline becomes the call's deadline. Connections are shared
     * and reused across requests and threads.
     *
     * Options: protos (paths), descriptors (base64 FileDescriptorSet), tls
     * (true, or [cafile, cert, key, server_name, verify]), metadata
     * (sent with every call), timeout (seconds, default 30). A relative path
     * is one from the directory that the code is in when it makes the client.
     */
    #[\Cairo\Internal\Copied]
    final class Client
    {
        /** @var array{protos: list<string>, cafile: string, cert: string, key: string} as Go reads them */
        private readonly array $files;
        /** @var array{int, string}|null what every call fails with: a file that the code may not name to Go */
        private readonly ?array $refused;

        /** @param array<string, mixed> $options */
        public function __construct(private readonly string $target, private readonly array $options = [])
        {
            $files = ['protos' => [], 'cafile' => '', 'cert' => '', 'key' => ''];
            $refused = null;
            $code = Code::INTERNAL;
            try {
                foreach ((array) ($options['protos'] ?? []) as $proto) {
                    $files['protos'][] = \cairo_go_file('protos', (string) $proto);
                }
                $code = Code::UNAVAILABLE;
                $tls = $options['tls'] ?? null;
                if (is_array($tls)) {
                    $files['cafile'] = \cairo_go_file('cafile', (string) ($tls['cafile'] ?? ''), false);
                    $files['cert'] = \cairo_go_file('cert', (string) ($tls['cert'] ?? ''));
                    if ($files['cert'] !== '') {   // without one a key is not read
                        $files['key'] = \cairo_go_file('key', (string) ($tls['key'] ?? ''));
                    }
                }
            } catch (\ValueError $e) {
                $refused = [$code, $e->getMessage()];
            }
            $this->files = $files;
            $this->refused = $refused;
        }

        /**
         * Calls a unary method and returns the reply as a protojson array.
         * A status other than OK throws Cairo\Grpc\ClientException with its code.
         *
         * @param mixed $request an array, or a message with toArray(); for a method whose message is a
         *        google.protobuf type, what protojson has for that type (a string for a StringValue)
         * @param array{metadata?: array<string, string|list<string>>, timeout?: float} $options
         * @return array<string, mixed> the same: only such a method's reply can be something else
         */
        public function call(string $method, mixed $request, array $options = []): mixed
        {
            return $this->invoke($method, $request, $options)->message;
        }

        /**
         * Like call(), with the reply's headers and trailers.
         *
         * @param array{metadata?: array<string, string|list<string>>, timeout?: float} $options
         */
        public function invoke(string $method, mixed $request, array $options = []): Reply
        {
            $result = \Cairo\Internal\Go::call('grpc.call', $this->payload($method, $request, $options, 30));
            if (!($result['ok'] ?? false)) {
                throw new ClientException((int) ($result['code'] ?? Code::UNKNOWN), (string) ($result['error'] ?? 'call failed'));
            }
            return new Reply($result['message'], $result['headers'] ?: [], $result['trailers'] ?: []);
        }

        /**
         * @param array<string, mixed> $options
         * @return array<string, mixed>
         */
        private function payload(string $method, mixed $request, array $options, float $timeout): array
        {
            if ($this->refused !== null) {
                throw new ClientException(...$this->refused);
            }
            $tls = $this->options['tls'] ?? false;
            $tlsOpts = is_array($tls) ? $tls : [];
            $metadata = [];
            foreach ([$this->options['metadata'] ?? [], $options['metadata'] ?? []] as $set) {
                foreach ($set as $key => $value) {
                    $metadata[strtolower((string) $key)] = array_map('strval', (array) $value);
                }
            }
            return [
                'target' => $this->target,
                'method' => $method,
                'protos' => $this->files['protos'],
                'descriptors' => (string) ($this->options['descriptors'] ?? ''),
                'message' => Stream::encode($request),
                'metadata' => (object) $metadata,
                'timeout' => (float) ($options['timeout'] ?? $this->options['timeout'] ?? $timeout),
                'tls' => [
                    'enabled' => $tls !== false,
                    'cafile' => $this->files['cafile'],
                    'cert' => $this->files['cert'],
                    'key' => $this->files['key'],
                    'server_name' => (string) ($tlsOpts['server_name'] ?? ''),
                    'verify' => (bool) ($tlsOpts['verify'] ?? true),
                ],
            ];
        }

        /**
         * Opens a streaming call (client-streaming or bidirectional). $class
         * is the generated reply class recv() builds, or null for arrays.
         *
         * @param array{metadata?: array<string, string|list<string>>, timeout?: float} $options
         */
        public function stream(string $method, array $options = [], ?string $class = null): ClientStream
        {
            $r = Stream::call('grpc.stream.open', $this->payload($method, null, $options, 0) + ['owner' => \cairo_owner()], true);
            return new ClientStream((int) $r['id'], $class);
        }

        /**
         * Starts a server-streaming call with its one request; read the
         * replies with recv() or foreach.
         *
         * @param array{metadata?: array<string, string|list<string>>, timeout?: float} $options
         */
        public function serverStream(string $method, mixed $request, array $options = [], ?string $class = null): ClientStream
        {
            $stream = $this->stream($method, $options, $class);
            $stream->send($request);
            $stream->closeSend();
            return $stream;
        }
    }

    /**
     * A streaming call made with Client::stream() or serverStream(), or a
     * generated client's streaming method. send() and closeSend() for the
     * requests, recv() for the replies (null at the end; a failed call
     * throws Cairo\Grpc\ClientException). Iterating reads the replies. Generated
     * clients type it as ClientStream<Request, Reply>.
     *
     * @template TRequest
     * @template TReply
     * @implements \IteratorAggregate<int, TReply>
     */
    final class ClientStream implements \IteratorAggregate
    {
        private bool $closed = false;
        /** @var array<string, list<string>> */
        private array $headers = [];
        /** @var array<string, list<string>> */
        private array $trailers = [];
        /** @var list<mixed> replies that Go read ahead of recv() */
        private array $ahead = [];

        /** @internal */
        public function __construct(private readonly int $id, private readonly ?string $class = null)
        {
        }

        public function __destruct()
        {
            $this->close();
        }

        /** @param TRequest $message */
        public function send(mixed $message): void
        {
            // Queued by one call into Go, without a fiber switch, while the
            // queue has room; a full queue waits in a Go operation.
            $message = Stream::encode($message);
            $queued = \cairo_grpc_client_send($this->id, $message);
            if (is_array($queued)) {
                throw new ClientException($queued[0], $queued[1]);
            }
            if (!$queued) {
                Stream::call('grpc.stream.send', ['id' => $this->id, 'message' => $message], true);
            }
        }

        /**
         * No more requests: the server sees the end of the client's stream.
         * Returns once the requests that were sent are written.
         */
        public function closeSend(): void
        {
            Stream::call('grpc.stream.closeSend', ['id' => $this->id], true);
        }

        /** @return TReply|null */
        public function recv(): mixed
        {
            if ($this->ahead === []) {
                // One operation brings all that has arrived.
                $r = Stream::call('grpc.stream.recv', ['id' => $this->id], true);
                if (!empty($r['eof'])) {
                    $this->headers = $r['headers'] ?: [];
                    $this->trailers = $r['trailers'] ?: [];
                }
                // Another task may have brought some while this one waited.
                array_push($this->ahead, ...$r['messages'] ?? []);
                if ($this->ahead === []) {
                    return null;
                }
            }
            return Stream::decode(array_shift($this->ahead), $this->class);
        }

        /**
         * For client-streaming methods: end the requests and read the one reply.
         *
         * @return TReply
         */
        public function closeAndRecv(): mixed
        {
            $this->closeSend();
            $reply = $this->recv() ?? throw new ClientException(Code::INTERNAL, 'the server sent no reply');
            $this->recv();   // the end of the stream, with the trailers
            return $reply;
        }

        /** Cancels the call if it is still running. */
        public function close(): void
        {
            if (!$this->closed) {
                $this->closed = true;
                \cairo_go_call('grpc.stream.close', ['id' => $this->id]);
            }
        }

        /** @return array<string, list<string>> response headers, once the stream has ended */
        public function headers(): array
        {
            return $this->headers;
        }

        /** @return array<string, list<string>> trailers, once the stream has ended */
        public function trailers(): array
        {
            return $this->trailers;
        }

        /** @return \Generator<int, TReply> */
        public function getIterator(): \Generator
        {
            while (($m = $this->recv()) !== null) {
                yield $m;
            }
        }
    }

    /** @internal */
    final class Stream
    {
        /**
         * A Go operation of a stream. What fails on the stream of the call
         * being served is that call's status; on a stream this side opened
         * as a client ($client), it is the other server's.
         *
         * @param array<string, mixed> $payload
         */
        public static function call(string $op, array $payload, bool $client = false): array
        {
            $r = \Cairo\Internal\Go::call($op, $payload);
            if (!is_array($r) || !($r['ok'] ?? false)) {
                [$code, $text] = [(int) ($r['code'] ?? Code::UNKNOWN), (string) ($r['error'] ?? 'stream failed')];
                throw $client ? new ClientException($code, $text) : new Exception($code, $text);
            }
            return $r;
        }

        public static function encode(mixed $message): mixed
        {
            if (is_object($message)) {
                return method_exists($message, 'toArray') ? $message->toArray() : get_object_vars($message);
            }
            return $message;
        }

        public static function decode(mixed $message, ?string $class): mixed
        {
            return $class !== null ? $class::fromArray((array) $message) : $message;
        }
    }

    final class Reply
    {
        /**
         * @param array<string, mixed> $message protojson
         * @param array<string, list<string>> $headers
         * @param array<string, list<string>> $trailers
         */
        public function __construct(
            public readonly mixed $message,
            public readonly array $headers,
            public readonly array $trailers,
        ) {
        }
    }
}
