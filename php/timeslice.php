<?php
/**
 * App::timeSlice(): how the fiber that has computed for a whole slice gives
 * way to the thread's other fibers.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    use Cairo\App;

    // The watcher reads each request thread's CPU clock, which tells a fiber
    // that computes from one whose thread waits, where the requests of a
    // thread take turns: in fiber mode.
    Scheduler::onStart(static function (Scheduler $scheduler): void {
        if ($scheduler->isolated || Runtime::$commandLine) {
            return;
        }
        if (Main::$app === null) {
            \cairo_timeslice_thread();
        } else {
            // A program's tasks take turns from its start, whether it serves
            // later or not, and in every mode of its requests.
            slices(Main::$app);
        }
    });
    Main::onSetting('timeSlice', slices(...));
    Main::onAlone(static fn () => \cairo_error_handler_stays());

    /** The slices of a program's tasks: what $app says now. */
    function slices(App $app): void
    {
        Go::callNow('slices.program', ['seconds' => $app->slice()]);
        \cairo_timeslice_thread();
    }

    // The last error of a call is each request's own (last_errors.c): an
    // offload thread runs the jobs of every request on PHP's main context,
    // so each job begins with none, whatever ran on the thread before it.
    OffloadWorker::onStart(static function (OffloadWorker $worker): void {
        $worker->beforeJob(static function (): void {
            \cairo_last_errors_forget();
        });
    });

    /**
     * Called inside the running fiber when the watcher found that it has
     * computed for a slice of $seconds, at a place where a fiber may be
     * switched (internal/sapi/timeslice.c). $file is the file of the code
     * that runs. Not inside Cairo's own PHP code, which counts on running
     * from one wait to the next undisturbed: whether the fiber gave way.
     */
    function endSlice(?string $file, float $seconds): bool
    {
        if ($file === null || isset(Runtime::$files[$file])) {
            return false;
        }
        Scheduler::instance()->waits->giveWay(\Cairo\Context::current(), $seconds);
        return true;
    }
}
