<?php
/**
 * The servers of a Cairo\App: those server.php declares and those cairo.yml
 * does, which http() and grpc() return for server.php to add its routes and
 * services to.
 */

declare(strict_types=1);

namespace Cairo {

    /** @internal declare the servers on Cairo\App, which uses this */
    trait AppServers
    {
        /** @var array<string, list<Http\Server|Grpc\Server>> the name of an extension => the servers declared with it */
        private array $servers = ['http' => [], 'grpc' => []];
        /** @var array<string, Http\Server> the HTTP servers cairo.yml declares, by address */
        private array $httpInFile = [];
        /** @var array<string, Grpc\Server> the gRPC servers cairo.yml declares, by address */
        private array $grpcInFile = [];

        /**
         * An HTTP server on $listen (":8080", "127.0.0.1:8080"). The one
         * cairo.yml declares on $listen, or with no $listen its first, is
         * returned as the file set it up, for server.php to add its routes.
         */
        public function http(?string $listen = null): Http\Server
        {
            if ($listen === null) {
                return $this->httpInFile[array_key_first($this->httpInFile) ?? throw self::noneInFile('http')];
            }
            return $this->httpInFile[$listen] ?? ($this->servers['http'][] = new Http\Server($listen, $this));
        }

        /**
         * A gRPC server on $listen (":50051"). The one cairo.yml declares on
         * $listen, or with no $listen its first, is returned as the file set
         * it up, for server.php to add its services.
         */
        public function grpc(?string $listen = null): Grpc\Server
        {
            if ($listen === null) {
                return $this->grpcInFile[array_key_first($this->grpcInFile) ?? throw self::noneInFile('grpc')];
            }
            return $this->grpcInFile[$listen] ?? ($this->servers['grpc'][] = new Grpc\Server($listen, $this));
        }

        /** @internal a server that a program made itself (Internal\Main) */
        public function adopt(string $kind, Http\Server|Grpc\Server $server): void
        {
            Internal\Main::open($this);
            $this->servers[$kind][] = $server;
        }

        /** @internal the place of $server among the App's servers of its kind */
        public function indexOf(string $kind, object $server): int
        {
            return (int) array_search($server, $this->servers[$kind], true);
        }

        private static function noneInFile(string $kind): \LogicException
        {
            return new \LogicException("$kind(): cairo.yml declares no $kind server; name the address to listen on");
        }

        /**
         * Sets what cairo.yml sets (config.File.Declaration in Go): the
         * App's settings, and its servers.
         *
         * @param array{app: list<array{0: string, 1: list<mixed>, 2: string}>, http: list<array{listen: string, calls: list<array{0: string, 1: list<mixed>, 2: string}>}>, grpc: list<array{listen: string, calls: list<array{0: string, 1: list<mixed>, 2: string}>}>} $config
         */
        private function startFrom(array $config): void
        {
            $this->configure($config['app']);
            foreach ($config['http'] as $server) {
                $this->httpInFile[$server['listen']] = $this->servers['http'][] = new Http\Server($server['listen'], $this, $server['calls']);
                $this->configured['http'] ??= 'cairo.yml';
            }
            foreach ($config['grpc'] as $server) {
                $this->grpcInFile[$server['listen']] = $this->servers['grpc'][] = new Grpc\Server($server['listen'], $this, $server['calls']);
                $this->configured['grpc'] ??= 'cairo.yml';
            }
        }
    }
}
