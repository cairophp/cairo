<?php

// A page that fails after its last line: the callback of its buffer throws
// when PHP ends the buffer. It is answered with a 500, as under PHP-FPM,
// and its thread takes the next request.

ob_start(static function (string $page): string {
    throw new RuntimeException('the page failed late');
});
echo "page\n";
