#!/usr/bin/env bash
# Checks the struct layouts that Cairo copied from PHP's extensions against
# the PHP that was just built:
#
#   scripts/check-layouts.sh PHP_CONFIG SOURCE [CFLAGS...]
#
# PHP_CONFIG is the php-config of the PHP that Cairo will be built against
# and SOURCE is that PHP's source: its directory, or php.net's archive of it
# (php-VERSION.tar.xz), from which the headers that PHP does not install are
# taken. CFLAGS name the headers of libxml2, OpenSSL and libpq where
# pkg-config does not. Nothing is run: scripts/php-layouts/check.c is
# compiled, and a field that is not where Cairo's copy has it fails there.
set -euo pipefail

php_config="${1:?usage: check-layouts.sh PHP_CONFIG SOURCE [CFLAGS...]}"
source="${2:?usage: check-layouts.sh PHP_CONFIG SOURCE [CFLAGS...]}"
shift 2
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# The headers that no PHP installs. Those that it does install are read
# where it installed them, which comes first below.
private=(ext/openssl/php_openssl.h ext/pdo_pgsql/php_pdo_pgsql_int.h ext/libxml/php_libxml.h
	ext/intl/php_intl.h ext/intl/intl_error.h ext/intl/collator/collator_sort.h ext/posix/php_posix.h
	ext/sockets/php_sockets.h ext/mysqli/php_mysqli_structs.h ext/mysqli/mysqli_mysqlnd.h ext/zlib/php_zlib.h)
# And a directory of them: mysqli's header needs mysqlnd's, which a PHP
# installs only where it was built with mysqlnd.
private_dirs=(ext/mysqlnd)
tmp=""
trap '[ -z "$tmp" ] || rm -rf "$tmp"' EXIT
if [ -f "$source" ]; then
	tmp="$(mktemp -d)"
	tar -xJf "$source" -C "$tmp" --strip-components=1 --wildcards "${private[@]/#/*/}" "${private_dirs[@]/#/*/}"
	source="$tmp"
fi
for dir in "${private_dirs[@]}"; do
	if [ ! -d "$source/$dir" ]; then
		echo "check-layouts: $source has no $dir: give the directory or the archive of PHP's source" >&2
		exit 1
	fi
done
for header in "${private[@]}"; do
	if [ ! -f "$source/$header" ]; then
		echo "check-layouts: $source has no $header: give the directory or the archive of PHP's source" >&2
		exit 1
	fi
done

libs=()
if command -v pkg-config >/dev/null; then
	for lib in libxml-2.0 openssl libpq icu-uc; do
		if pkg-config --exists "$lib"; then
			read -r -a flags <<<"$(pkg-config --cflags "$lib")"
			libs+=("${flags[@]}")
		fi
	done
fi
read -r -a includes <<<"$("$php_config" --includes)"
"${CC:-cc}" -fsyntax-only -std=gnu11 "${includes[@]}" -I"$source" -I"$root/internal/sapi" \
	"${libs[@]}" "$@" "$root/scripts/php-layouts/check.c"
echo "check-layouts: the copied layouts are this PHP's ($("$php_config" --version))"
