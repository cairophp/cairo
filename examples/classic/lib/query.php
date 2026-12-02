<?php

// For site/noted.php, which loads it late: the request's query string.

return $_SERVER['QUERY_STRING'] . ' from ' . $_SERVER['REMOTE_ADDR'];
