<?php

// An answer with the status of ?code=, in one piece or, with ?flush, sent
// as it is written: the client gets the same either way.

http_response_code((int) ($_GET['code'] ?? 200));
echo 'body-', (int) ($_GET['code'] ?? 200);
if (isset($_GET['flush'])) {
    flush();
    echo '-more';
}
