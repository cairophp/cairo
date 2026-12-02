<?php

// One allocation past PHP's hard memory limit (twice memory_limit), where
// PHP 8.6 ends its process: a fatal error of this request, as passing
// memory_limit is, and the server takes the next.

ini_set('memory_limit', '16M');
echo "partial\n";
echo strlen(sprintf('%0100000000d', 1)), "\n";
