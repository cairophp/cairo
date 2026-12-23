# The wire format between Go and PHP

Values cross between Go and the PHP threads in a small binary format, not
as JSON text: the events Go sends (requests, results), the arguments PHP
passes to Go, and the arguments and results of
[native functions](native-functions.md). You do not need this page to use
Cairo. It is for whoever writes another encoder or decoder of the format.

This is version 1. A change that code outside Cairo would have to follow
raises the number.

## A value

A value is one tag byte and its payload. Numbers are little-endian.

| Tag | Value | Payload |
|---|---|---|
| 0 | null | none |
| 1 | false | none |
| 2 | true | none |
| 3 | integer | 8 bytes, signed |
| 4 | float | 8 bytes, IEEE 754 |
| 5 | string | a 32-bit length, then that many bytes: any bytes, no encoding is assumed |
| 6 | list | a 32-bit count, then that many values |
| 7 | map | a 32-bit count, then that many pairs: a key (a 32-bit length and its bytes), then a value |
| 8 | JSON text | a 32-bit length, then JSON text, which PHP decodes as `json_decode()` would |

PHP has one array type: a list is an array with the keys 0, 1, 2 and so on,
a map an array with string keys, and an empty list and an empty map are the
same empty array. An encoder may write either for it, and a decoder into a
typed language takes an empty list where it expects a map.

Go writes the keys of a map in the order of their bytes and the fields of
a struct in the order they are declared.

## Limits a decoder enforces

- Every length and count is checked against the bytes that are left before
  anything is allocated for it.
- Lists and maps nest 64 levels at most in a value.
- Bytes after the value are an error, and so is a tag that is none of the
  nine.

## Test vectors

`internal/wire/testdata/vectors.txt` in the Cairo repository is the format
in examples: values that every decoder must read the same, with what they
are as JSON, and malformed bytes that every decoder must refuse. Cairo's
decoder in Go and the one in C, which builds PHP arrays, are tested against
that file, and an encoder or decoder in another language should be too.
