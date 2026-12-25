<?php

// Calls of server.php with an object where PHP's function takes a string,
// from a file that declares strict types: PHP refuses the object, and the
// caller gets its error.

declare(strict_types=1);

return static fn (string $what, string ...$texts): mixed => match ($what) {
    'lookup' => gethostbyname(new Text($texts[0])),
    'move' => move_uploaded_file($texts[0], new Text($texts[1])),
};
