<?php

// What PHP keeps for the whole PHP request, each a text of this file.

declare(ticks=1);

if (true) {
    class KeptStream
    {
        public $context;
        private int $at = 0;
        private string $text = '';

        public function stream_open($path, $mode, $options, &$opened)
        {
            $this->text = strtoupper(substr($path, 7));
            return true;
        }

        public function stream_read($n)
        {
            $read = substr($this->text, $this->at, $n);
            $this->at += strlen($read);
            return $read;
        }

        public function stream_eof()
        {
            return $this->at >= strlen($this->text);
        }

        public function stream_stat()
        {
            return [];
        }
    }

    class KeptFilter extends php_user_filter
    {
        public function filter($in, $out, &$consumed, bool $closing): int
        {
            while ($bucket = stream_bucket_make_writeable($in)) {
                $bucket->data = strrev($bucket->data);
                $consumed += $bucket->datalen;
                stream_bucket_append($out, $bucket);
            }
            return PSFS_PASS_ON;
        }
    }
}

$n = $_GET['n'];
$is = [];
$is['nothing of another script'] = [in_array('kept', stream_get_wrappers(), true), in_array('kept.back', stream_get_filters(), true),
    stream_context_get_options(stream_context_get_default()), error_get_last(), json_last_error(), ob_get_status(true), @strtok('-')] === [false, false, [], null, 0, [], false];
$ticks = 0;
register_tick_function(function () use (&$ticks) {
    $ticks++;
});
$is['registered'] = stream_wrapper_register('kept', 'KeptStream') && stream_filter_register('kept.back', 'KeptFilter');
stream_context_set_default(['http' => ['user_agent' => "kept-agent-$n"]]);
$token = strtok("kept-$n-b", '-');
set_error_handler(function (int $level, string $message) use (&$handled) {
    $handled = $message;
    return true;
});
ob_start(fn (string $text) => "[$text]");
echo $n;
json_decode('{kept');
putenv("KEPT=$n");

usleep(random_int(500, 8000));

$is['tokens'] = [$token, strtok('-')] === ['kept', $n];
$is['wrapper'] = file_get_contents('kept://hello') === 'HELLO';
$file = fopen('php://memory', 'w+');
fwrite($file, 'abc');
rewind($file);
stream_filter_append($file, 'kept.back', STREAM_FILTER_READ);
$is['filter'] = stream_get_contents($file) === 'cba';
$is['context'] = stream_context_get_options(stream_context_get_default()) === ['http' => ['user_agent' => "kept-agent-$n"]];
$is['json'] = json_last_error() === JSON_ERROR_SYNTAX;
$is['environment'] = getenv('KEPT') === $n;
trigger_error("kept-warning-$n", E_USER_WARNING);
$is['error handler'] = $handled === "kept-warning-$n";
$is['ticks'] = $ticks > 10;
ob_end_flush();
$cycle = new ArrayObject();
$cycle['file'] = fopen('kept://cycle', 'r');
$cycle['self'] = $cycle;
unset($cycle);
register_shutdown_function(function () use ($n) {
    echo " and $n at the end\n";
});
echo ' ', implode(', ', array_keys(array_filter($is, fn (bool $right) => !$right))) ?: 'right';
