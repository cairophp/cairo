<?php

// An upload is moved under the open_basedir of test/open_basedir_test.go,
// which lists this directory and the one the file is moved to
// (CAIRO_TEST_MOVED), and not the directory the server keeps its uploads in.
// ?how= names what is tried, ?name= the file it is moved to.

declare(strict_types=1);

use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Internal\Form;

/** What PHP said while $call ran, and what it returned. */
function heard(Closure $call): array
{
    $heard = [];
    set_error_handler(static function (int $level, string $message) use (&$heard): bool {
        $heard[] = $message;
        return true;
    });
    try {
        return ['result' => $call(), 'heard' => $heard];
    } finally {
        restore_error_handler();
    }
}

return static function (Request $req): array {
    $file = $req->file('doc');
    $target = getenv('CAIRO_TEST_MOVED') . '/' . basename((string) $req->query('name'));
    $outside = (string) getenv('CAIRO_TEST_OUTSIDE');
    $answer = ['reads it where it is kept' => @file_get_contents($file->path) !== false];
    switch ($req->query('how')) {
        case 'function':
            $answer['moved'] = move_uploaded_file($file->path, $target);
            break;
        case 'method':
            $file->moveTo($target);
            $answer['moved'] = true;
            break;
        case 'outside':
            // The place to move to is outside the setting: PHP refuses it,
            // and the upload is the request's to move still.
            $answer['refused'] = heard(static fn (): bool => move_uploaded_file($file->path, dirname($outside) . '/moved'));
            $answer['moved'] = move_uploaded_file($file->path, $target);
            break;
        case 'nowhere':
            // No such directory: PHP says so, as it does of its own uploads.
            $answer['refused'] = heard(static fn (): bool => move_uploaded_file($file->path, dirname($target) . '/none/file'));
            $answer['moved'] = move_uploaded_file($file->path, $target);
            break;
        case 'forged':
            // A file that the server wrote for no upload, in the runtime's
            // own list of this request's uploads.
            $list = new ReflectionProperty(Form::class, 'uploads');
            $list->setValue(null, [$outside => Context::current()->requestId] + $list->getValue());
            $answer['listed'] = is_uploaded_file($outside);
            $answer['moved'] = @move_uploaded_file($outside, $target);
            break;
    }
    $answer['content'] = @file_get_contents($target);
    return $answer;
};
