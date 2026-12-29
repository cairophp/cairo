<?php
/**
 * Routes that a handler compiled into the binary answers, in Go or in Rust,
 * with no PHP: Cairo\Http\Server takes one where it takes a PHP handler.
 * The class says the language, and the server checks it as it starts.
 */

declare(strict_types=1);

namespace Cairo\Http {

    /**
     * The route is answered by the Go handler registered under $name with
     * cairo.Route(), on Go's HTTP server: no PHP thread, no framework.
     *
     *     $http->get('/api/v1/chirps', new GoRoute('chirps.feed'));
     *
     * What Cairo does in Go runs around it (use(), metrics(), the timeout,
     * compress(), post_max_size); what PHP does does not (a framework's
     * middleware, sessions, authentication). A name that the binary has
     * no Go route under stops the server before it listens; `cairo funcs`
     * lists the routes. cache() and streamBody() do not apply.
     */
    #[\Cairo\Internal\Copied]
    final class GoRoute
    {
        public function __construct(public readonly string $name)
        {
        }
    }

    /**
     * The route is answered by the Rust handler registered under $name with
     * `route` in the cairo::module! of the binary's Rust library, as
     * GoRoute is by a Go one.
     *
     *     $http->get('/api/v1/chirps/{chirp}', new RustRoute('chirps.show'));
     */
    #[\Cairo\Internal\Copied]
    final class RustRoute
    {
        public function __construct(public readonly string $name)
        {
        }
    }
}
