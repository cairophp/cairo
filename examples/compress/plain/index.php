<?php

// Served with no declaration: cairo serve examples/compress/plain --compress

declare(strict_types=1);

header('Content-Type: text/html; charset=utf-8');
echo "<!DOCTYPE html>\n<title>Posts</title>\n";
for ($i = 1; $i <= 120; $i++) {
    echo "<article id=\"post-{$i}\"><h2>Post number {$i}</h2><p>What the server answers is text, and text repeats itself.</p></article>\n";
}
