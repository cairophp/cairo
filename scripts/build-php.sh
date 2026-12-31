#!/usr/bin/env bash
# Builds a thread-safe (ZTS) PHP with the embed SAPI (libphp.so), which Cairo
# links against. Usage: scripts/build-php.sh [version] [prefix]
set -euo pipefail

VERSION="${1:-8.6.1}"
PREFIX="${2:-/opt/php-zts}"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
SCRIPTS="$(cd "$(dirname "$0")" && pwd)"
# PHP_SHA256 for a version that scripts/php-sha256 does not list.
SUM="${PHP_SHA256:-$(awk -v v="$VERSION" '$1 == v { print $2 }' "$SCRIPTS/php-sha256")}"
[ -n "$SUM" ] || { echo "PHP $VERSION: no SHA-256 in scripts/php-sha256 (or PHP_SHA256)" >&2; exit 1; }

curl -fsSL --retry 5 --retry-delay 2 --retry-all-errors \
  "https://www.php.net/distributions/php-${VERSION}.tar.xz" -o "$WORK/php.tar.xz"
echo "$SUM  $WORK/php.tar.xz" | sha256sum -c --quiet -
tar -xJf "$WORK/php.tar.xz" -C "$WORK"
"$SCRIPTS/patch-php.sh" "$WORK/php-${VERSION}"
cd "$WORK/php-${VERSION}"
./buildconf --force

# The extensions most PHP apps and frameworks expect (Laravel, Symfony,
# WordPress), plus opcache, which Cairo loads by default, and pdo_pgsql, on
# the system's libpq (Cairo parks a fiber where libpq waits for the server:
# internal/sapi/libpq_wait.c). Left out: ext/pgsql, readline.
# pcntl is for the signals of `cairo php` scripts: internal/sapi/signals.c
# takes it out of a server, and its fork out of both. System packages
# (Debian/Ubuntu):
#   build-essential autoconf bison re2c pkg-config libxml2-dev libsqlite3-dev
#   libcurl4-openssl-dev libssl-dev libonig-dev libicu-dev libsodium-dev
#   libzip-dev zlib1g-dev libbz2-dev libgmp-dev libpng-dev libjpeg-dev
#   libwebp-dev libfreetype-dev libpq-dev
./configure \
  --prefix="$PREFIX" \
  --enable-zts \
  --enable-embed=shared \
  --disable-cgi \
  --disable-phpdbg \
  --enable-cli \
  --enable-opcache \
  --enable-pdo \
  --enable-mysqlnd \
  --with-pdo-mysql=mysqlnd \
  --with-mysqli=mysqlnd \
  --with-pdo-sqlite \
  --with-sqlite3 \
  --with-curl \
  --with-openssl \
  --enable-mbstring \
  --enable-intl \
  --with-sodium \
  --with-zip \
  --with-zlib \
  --with-bz2 \
  --with-gmp \
  --enable-bcmath \
  --enable-calendar \
  --enable-exif \
  --enable-sockets \
  --enable-pcntl \
  --enable-gd \
  --with-jpeg \
  --with-webp \
  --with-freetype \
  --with-iconv \
  --without-readline \
  --without-pgsql \
  --with-pdo-pgsql
make -j"$(nproc)"
make install
# The struct layouts that Cairo copied from PHP's extensions are this PHP's
# (internal/sapi/copied_layouts.h), while its source is still here.
"$SCRIPTS/check-layouts.sh" "$PREFIX/bin/php-config" "$WORK/php-${VERSION}"
echo "PHP $VERSION (ZTS, embed) installed in $PREFIX"
