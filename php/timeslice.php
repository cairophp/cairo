<?php
/**
 * App::timeSlice(): how the fiber that has computed for a whole slice gives
 * way to the thread's other fibers.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    // The watcher reads each request thread's CPU clock, which tells a fiber
    // that computes from one whose thread waits, where the requests of a
    // thread take turns: in fiber mode.
    Scheduler::onStart(static function (Scheduler $scheduler): void {
        if (!$scheduler->app()->isolated() && PHP_SAPI !== 'cli') {
            \cairo_timeslice_thread();
        }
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
