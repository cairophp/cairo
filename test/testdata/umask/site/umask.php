<?php

// For test/umask_test.go. With ?n: reads the umask that many times, as code
// does for the mode of each file it writes. With ?set: sets the umask and
// says what it was and what it is then. With neither: what the kernel says
// the process's is.

declare(strict_types=1);

header('Content-Type: text/plain');
if (isset($_GET['set'])) {
    echo decoct(umask((int) octdec($_GET['set']))), ',', decoct(umask());
    return;
}
if (isset($_GET['n'])) {
    $seen = [];
    for ($i = (int) $_GET['n']; $i > 0; $i--) {
        $seen[umask()] = true;
    }
    echo implode(',', array_map('decoct', array_keys($seen)));
    return;
}
preg_match('/^Umask:\s*(\d+)/m', (string) file_get_contents('/proc/self/status'), $found);
echo ltrim($found[1] ?? '?', '0') ?: '0';
