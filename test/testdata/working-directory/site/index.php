<?php

// The working directory of a script, and of its shutdown function after the
// script went elsewhere.

header('Content-Type: text/plain');
echo getcwd(), "\n";
register_shutdown_function(static function (): void {
    echo getcwd(), "\n";
});
chdir(sys_get_temp_dir());
