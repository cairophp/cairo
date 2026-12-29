<?php
/**
 * What `cairo gen` writes of a gRPC service, as the server reads it: the
 * attribute on the generated interface, which names the service and the
 * class with its compiled .proto file.
 */

declare(strict_types=1);

namespace Cairo\Grpc {

    /**
     * On each interface that `cairo gen` writes for a service: the service's
     * name and the generated class with its compiled .proto file. A server
     * finds it when a class that implements the interface is registered
     * (Cairo\Grpc\Server::service()).
     */
    #[\Attribute(\Attribute::TARGET_CLASS)]
    #[\Cairo\Internal\Copied]
    final class Service
    {
        /** @param class-string $proto */
        public function __construct(public readonly string $name, public readonly string $proto)
        {
        }
    }
}

namespace Cairo\Internal {

    use Cairo\Grpc\Service;

    /** Finds the service that a handler is for. */
    final class GrpcServices
    {
        private const REGENERATE = 'Run `cairo gen` again if an older version of it wrote the interface';

        /**
         * The services whose generated interfaces $handler implements.
         *
         * @return array<class-string, Service> by interface
         */
        public static function of(object|string $handler): array
        {
            $class = new \ReflectionClass($handler);
            $found = [];
            foreach ($class->isInterface() ? [$class] : $class->getInterfaces() as $interface) {
                foreach ($interface->getAttributes(Service::class) as $attribute) {
                    $found[$interface->getName()] = $attribute->newInstance();
                }
            }
            return $found;
        }

        /**
         * What Server::service() was given, checked: the service's name, its
         * handler, and the generated class with the compiled .proto file, or
         * null when the service is one of the server's .proto files.
         *
         * @return array{string, mixed, ?class-string}
         */
        public static function declared(object|string $service, object|string|null $handler): array
        {
            if ($handler === null) {
                return self::only($service);
            }
            if (is_object($service)) {
                throw new \InvalidArgumentException('Cairo\Grpc\Server::service(): give the handler alone, or the interface or the name of its service first');
            }
            $generated = interface_exists($service) ? self::of($service)[(new \ReflectionClass($service))->getName()] ?? null : null;
            if ($generated !== null) {
                self::check($handler);
                if (!is_a($handler, $service, true)) {
                    throw new \InvalidArgumentException(self::name($handler) . " does not implement $service");
                }
                return [$generated->name, $handler, $generated->proto];
            }
            if (str_contains($service, '\\')) {   // no name of a .proto file has one
                throw new \InvalidArgumentException("$service is not an interface that `cairo gen` wrote for a gRPC service. " . self::REGENERATE);
            }
            return [$service, $handler, null];
        }

        /** @return array{string, mixed, class-string} the one service that $handler is for */
        private static function only(object|string $handler): array
        {
            self::check($handler);
            $found = self::of($handler);
            $name = self::name($handler);
            if ($found === []) {
                throw new \InvalidArgumentException("$name implements no interface that `cairo gen` wrote for a gRPC service. " . self::REGENERATE
                    . ". For a handler without generated classes name the .proto file and the service: ->proto('orders.proto')->service('orders.Orders', $name::class)");
            }
            if (count($found) > 1) {
                throw new \InvalidArgumentException("$name implements " . implode(' and ', array_keys($found))
                    . '. Say which service this is: ->service(' . array_key_first($found) . "::class, $name::class)");
            }
            $service = reset($found);
            return [$service->name, $handler, $service->proto];
        }

        /** Refuses what each call would fail with: a class is made with no arguments, once per PHP thread. */
        private static function check(object|string $handler): void
        {
            if (is_object($handler)) {
                return;
            }
            if (!class_exists($handler)) {
                throw new \InvalidArgumentException("Cairo\\Grpc\\Server::service(): there is no class $handler");
            }
            $class = new \ReflectionClass($handler);
            if (!$class->isInstantiable()) {
                throw new \InvalidArgumentException("Cairo\\Grpc\\Server::service(): no object can be made of $handler");
            }
            if (($class->getConstructor()?->getNumberOfRequiredParameters() ?? 0) > 0) {
                throw new \InvalidArgumentException("The constructor of $handler has arguments, so make the object yourself: ->service(new $handler(...))");
            }
        }

        private static function name(object|string $handler): string
        {
            return is_object($handler) ? $handler::class : $handler;
        }
    }
}
