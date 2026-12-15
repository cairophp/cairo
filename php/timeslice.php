<?php
/**
 * App::timeSlice(): how the fiber that has had its PHP thread for a whole
 * slice gives way to the thread's other fibers.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    /**
     * Called inside the running fiber when Go found that it has had the
     * thread for a slice of $seconds, at a place where a fiber may be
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
