<?php

// Whether the script's own directory has a note.txt: it has none. The one
// that server.php looked at is in the directory the server was started in.

header('Content-Type: text/plain');
var_export(is_file('note.txt'));
