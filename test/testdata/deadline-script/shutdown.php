<?php

// Leaves its shutdown a function of PHP's own that goes on for longer than
// the code of a stopped request may, and with ?wait is told of its deadline
// before that.
if (isset($_GET['after'])) {
    register_shutdown_function('shell_exec', 'sleep 0.6');
}
try {
    usleep((int) ($_GET['wait'] ?? 0));
} catch (Cairo\Context\DeadlineExceeded) {
}
echo 'page';
