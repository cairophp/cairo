<?php

// Is the file that loads the runtime one of the runtime's own, which the
// deadline does not stop?
class_exists(Cairo\Context::class);
$file = (new ReflectionClass(Cairo\Internal\PlainRequest::class))->getFileName();
echo isset(Cairo\Internal\Runtime::$files[$file]) ? 'yes' : 'no';
