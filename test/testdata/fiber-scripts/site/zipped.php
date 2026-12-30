<?php

// zlib's handler of the output, which reads what the script's own client
// accepts and keeps it for the length of the script.

ob_start('ob_gzhandler');
echo 'zipped ', $_GET['n'];
usleep(random_int(500, 5000));
echo ' ', str_repeat('.', 100 + (int) $_GET['n']);
usleep(random_int(500, 5000));
