<?php

// The call of server.php's /wait?as=float from a file that declares strict
// types: PHP refuses the float, and the answer is its error.

declare(strict_types=1);

return static function (): string {
    try {
        usleep(400000.0);
    } catch (TypeError $e) {
        return $e->getMessage();
    }
    return 'slept';
};
