<?php

// For test/umask_test.go: moves an upload and says which mode the moved
// file has, which PHP sets from the umask.

declare(strict_types=1);

header('Content-Type: text/plain');
$to = sys_get_temp_dir() . '/cairo-umask-' . bin2hex(random_bytes(6));
if (!move_uploaded_file($_FILES['doc']['tmp_name'] ?? '', $to)) {
    http_response_code(500);
    echo 'not moved';
    return;
}
echo decoct(fileperms($to) & 0777);
unlink($to);
