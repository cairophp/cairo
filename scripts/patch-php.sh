#!/usr/bin/env bash
# Repairs a PHP's own faults that Cairo's servers run into, in its source
# before it is built:
#
#   scripts/patch-php.sh SOURCE
#
# SOURCE is the directory of php.net's source of a release, 8.3 or later. A
# patch of scripts/php-patches that does not apply as it is stops the build:
# a release that has the repair itself needs its patch taken out of here.
set -euo pipefail

source="${1:?usage: patch-php.sh SOURCE}"
patches="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/php-patches"
[ ! -e "$source/.cairo-patched" ] || exit 0

# $object->method() where the method is static, in a trace of opcache's JIT:
# the frame can begin a page of the VM stack, and the page was not given back
# when the call ended. Everything after it wrote past the end of the page
# before (test/jit_static_call_test.go). Seen in the official PHP 8.3 to 8.6.
case "$(awk -F'"' '/define PHP_VERSION /{ print $2 }' "$source/main/php_version.h")" in
  8.3.*) jit_static_call=jit-static-call-8.3.patch ;;   # the JIT before IR
  *) jit_static_call=jit-static-call.patch ;;
esac
patch -d "$source" -p1 -N --fuzz=0 < "$patches/$jit_static_call"
touch "$source/.cairo-patched"
