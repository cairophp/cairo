<?php

// Included twice by errors.php: the closures of the first time are of code
// that PHP has compiled again since, so which one of the line is meant cannot
// be told.

return [fn () => Cairo\Http\Response::text('x'), fn () => Cairo\Http\Response::text('y')];
