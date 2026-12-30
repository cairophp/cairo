<?php
/**
 * The script of a request to Http\Server::scripts(): Go named it, and it
 * runs as PHP runs a request's script, in fiber mode beside others on its
 * thread.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    use Cairo\Context;
    use Cairo\Context\DeadlineExceeded;
    use Cairo\Http\Request;

    /** @internal */
    final class Scripts
    {
        /**
         * Runs the script of $req in this PHP request. What it echoes and the
         * headers it sets are the answer (isolated mode's classic answer).
         */
        public static function run(Request $req): void
        {
            if (Scheduler::instance()->isolated) {
                \cairo_http_input($req->body());
                self::runScript($req->event()['script']);
                return;
            }
            // Beside other scripts on this thread: with functions, classes
            // and globals of its own, and with Cairo's as the thread has them.
            Runtime::loadRest();
            Context::current()->root()->onces = [];
            \cairo_code_begin();
            $clean = true;
            try {
                $clean = self::runScript($req->event()['script']);
            } finally {
                \cairo_code_finish($clean);
            }
        }

        /**
         * Runs the script Go named for a request, after the superglobals
         * were filled.
         *
         * @param array{file: string, name: string, path_info: string, root: string, port: string} $script
         *
         * @return bool false when a fatal error ended it
         */
        public static function runScript(array $script): bool
        {
            $_SERVER['SCRIPT_FILENAME'] = $script['file'];
            $_SERVER['SCRIPT_NAME'] = $script['name'];
            $_SERVER['PHP_SELF'] = $script['name'] . $script['path_info'];
            $_SERVER['DOCUMENT_ROOT'] = $script['root'];
            $_SERVER['SERVER_PORT'] = $script['port'];
            $_SERVER['SERVER_SOFTWARE'] = 'Cairo';
            $_SERVER['GATEWAY_INTERFACE'] = 'CGI/1.1';
            $_SERVER['REQUEST_SCHEME'] = isset($_SERVER['HTTPS']) ? 'https' : 'http';
            if ($script['path_info'] !== '') {
                $_SERVER['PATH_INFO'] = $script['path_info'];
            } else {
                unset($_SERVER['PATH_INFO']);
            }
            // getenv() and $_ENV have these as under PHP-FPM, whatever the
            // script then does to $_SERVER.
            \cairo_cgi_env($_SERVER);
            // A web page's script, whatever the program that serves it is.
            \cairo_sapi_name_of_script();
            // In the script's directory, where its relative includes and
            // file names start (cairo_run_script() goes there).
            $clean = \cairo_run_script($script['file']);
            // Past the deadline the answer is a 504, as Go's own timeout gives:
            // an uncaught DeadlineExceeded made the script's status 500, and
            // which of the two the client got depended on which came first.
            if (Context::current()->err() instanceof DeadlineExceeded) {
                throw new DeadlineExceeded();
            }
            return $clean;
        }
    }
}
