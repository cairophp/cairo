<?php
/**
 * Cairo\Configured: what cairo.yml sets of an App or a server. The runtime
 * reads the file and the App starts from it, with the same setters
 * server.php calls; a setter that the file called is server.php's no more.
 */

declare(strict_types=1);

namespace Cairo {

    /** @internal what cairo.yml sets, on Cairo\App and its servers, which use this */
    trait Configured
    {
        /** @var array<string, string> a setter that cairo.yml called => where in the file */
        private array $configured = [];

        /**
         * Whether cairo.yml sets what $setter sets, or on an App, for
         * 'http' and 'grpc', whether it declares such a server (which
         * http() and grpc() with no address return): for a framework's
         * runner, which then leaves it to the file.
         */
        public function configured(string $setter): bool
        {
            return isset($this->configured[$setter]);
        }

        /**
         * Calls the setters that cairo.yml names, as server.php would: each
         * checks its value as it checks server.php's.
         *
         * @param list<array{0: string, 1: list<mixed>, 2: string}> $calls the setter, its arguments, where in the file
         */
        private function configure(array $calls): void
        {
            foreach ($calls as [$setter, $args, $where]) {
                if (!\in_array($setter, self::CONFIGURABLE, true)) {
                    throw new \LogicException("$where: no setting of " . static::class);
                }
                try {
                    $this->$setter(...$args);
                } catch (\InvalidArgumentException $e) {
                    throw new \InvalidArgumentException("$where: " . $e->getMessage(), 0, $e);
                }
            }
            // Only now: a setter that the file calls more than once refuses the code's calls, not the file's own.
            foreach ($calls as [$setter, , $where]) {
                $this->configured[$setter] ??= $where;
            }
        }

        /**
         * Refuses a setter whose setting cairo.yml set: the file and
         * server.php would each think theirs counts. The message names both
         * places, the file's and the code's that called the setter.
         */
        private function own(string ...$setters): void
        {
            foreach ($setters as $setter) {
                if (isset($this->configured[$setter])) {
                    $code = '';
                    foreach (\debug_backtrace(\DEBUG_BACKTRACE_IGNORE_ARGS, 5) as $call) {
                        if (isset($call['file']) && !isset(Internal\Runtime::$files[$call['file']])) {   // not Cairo's own: Cairo\Config calls it too
                            $code = " and in {$call['file']}:{$call['line']}";
                            break;
                        }
                    }
                    throw new \LogicException("$setter() is set in {$this->configured[$setter]}$code: set it in one place, cairo.yml or the code");
                }
            }
        }
    }
}
