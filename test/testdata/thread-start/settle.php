<?php

// Calls what Cairo's own PHP code settles a thread with.

declare(strict_types=1);

if (!class_exists('OtherChanges', false)) {
    final class OtherChanges
    {
        /** @var array<string, ?string> */
        public static array $changes = [];
    }
}

cairo_cserve();
cairo_thread_check_passed();
cairo_see_new_code();
cairo_session_refuse();
cairo_fiber_buffers();
cairo_env_local(OtherChanges::class, 'changes');
cairo_nonblocking([]);
