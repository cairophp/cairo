#!/usr/bin/env bash
# Builds Cairo as one static binary: a thread-safe (ZTS) PHP with the embed
# SAPI as a static library, its extensions and their C libraries all linked
# into the Go binary. Nothing else is needed at run time, not even libc.
#
# On Alpine (musl, Dockerfile.static) the binary is fully static and cannot
# load an extension: a static musl program has no dlopen(). On glibc
# (Dockerfile.gnu) everything but glibc itself is linked in and PHP's symbols
# are exported, so it loads extensions built with phpize against the same PHP:
# the build also writes that PHP's headers, php-config and phpize next to the
# binary (<output>-dev.tar.gz, PHP installed under /opt/cairo/phpA.B).
#
# Usage: scripts/build-static.sh [php-version] [output]
#   PHP_SRC, CURL_SRC, LIBZIP_SRC, ICU_SRC, ONIG_SRC, PG_SRC, MIMALLOC_SRC   unpacked sources to use instead of downloading
#   CURL_VERSION, CURL_SHA256   a library's release to build in, and the SHA-256 of its archive
#                       (the same for LIBZIP, ICU, ONIG, PG and MIMALLOC)
#   PHP_EXTENSIONS      configure flags for the extensions (default below)
#   EXTRA_EXTENSIONS    configure flags added to those, for PHP's own extensions
#                       left out by default and for the PECL ones below
#                       (--enable-apcu --enable-redis)
#   PHP_SHA256          the SHA-256 of php.net's archive of a PHP version that
#                       scripts/php-sha256 does not list
#   PECL_EXTENSIONS     PECL packages built in, as name-version=sha256, the
#                       SHA-256 of the package's archive
#                       (apcu-5.1.28=ca9c1820...): each is fetched from
#                       pecl.php.net into PHP's ext/, checked, and needs its
#                       flag in EXTRA_EXTENSIONS. The C
#                       libraries one needs must be there as static libraries
#                       (Dockerfile.static: APK_PACKAGES)
#   PHP_PREFIX          where PHP is installed (default: $WORK/php, and
#                       /opt/cairo/phpA.B on glibc, where the kit unpacks)
#   WORK                build directory (default: a temporary one). Reusing
#                       one skips the libraries and PHP already built there.
#   PHP_PGO=generate    compile a PHP that counts what its code runs, and link
#                       a binary that writes the counts into $WORK/pgo as it
#                       ends: the first of the two builds of a profile (gcc's
#                       profile-guided optimization). scripts/pgo-train is what
#                       such a binary is run with. It is no binary to serve with
#   PHP_PGO_PROFILE     a directory of such counts: PHP is compiled for what
#                       they say its code does. They must be of this compiler,
#                       this PHP version, this build directory and this code,
#                       or nothing is built (scripts/pgo-check.sh, and gcc's
#                       own check). A release's are pinned in
#                       scripts/pgo-profiles
#   PHP_PGO_NAME        what `cairo version` says the profile is (default: the
#                       directory): the image of scripts/pgo-profiles in a
#                       release
#   STAGE=libs          stop after the C libraries are built and their sources
#                       are removed
#   STAGE=php           stop after PHP is built and its sources are removed
#                       (Dockerfile.static caches each stage as its own layer)
#   STAGE=fetch         do what needs the network and stop: the Go modules, the
#                       crates of RUST_MODULE, the sources of PHP_EXT_LOCK and
#                       the look for vulnerabilities. A build after it with the
#                       same inputs and WORK needs no network (cairo-build fetch)
#   PHP_EXT_LOCK        an app's cairo.lock, whose PHP extensions are compiled
#                       in by scripts/cairo-ext: each source is fetched and
#                       checked against its pin, built as PHP builds its own,
#                       checked for symbols that the binary defines already,
#                       linked whole, and the binary is run with them (php -m,
#                       php --ri, a server on 4 threads). Needs a build without
#                       extensions in WORK first, whose modules it lists
#                       ($WORK/php-modules.txt)
#   CAIRO_VERSION       what `cairo version` prints (default: dev)
#   GO_MODULES          Go modules compiled in, the code of an app that registers
#                       native functions: each as module@version or the
#                       absolute path of its directory, separated by spaces
#                       (scripts/go-modules checks and adds them)
#   RUST_MODULE         the directory of a Rust package built in, the library of
#                       an app that registers native functions with the crate
#                       in rust/cairo (scripts/rust-lib.sh builds it with cargo,
#                       as its Cargo.lock says)
#   GO_VULNCHECK        report or strict: look for known vulnerabilities in the
#                       Go modules the build reaches (govulncheck) and in the
#                       crates of RUST_MODULE's Cargo.lock (cargo audit) before
#                       anything is built. strict fails the build on a finding,
#                       and when a check could not be made
set -euo pipefail

PHP_VERSION="${1:-8.6.1}"
OUT="${2:-dist/cairo}"
# Each library with the SHA-256 of the archive that is downloaded for it:
# another version needs its own.
CURL_VERSION="${CURL_VERSION:-8.24.0}"
CURL_SHA256="${CURL_SHA256:-fc2186817a3966cc99567da5d7284bcd5ed0538d654a634f666ebeeeebe4b174}"
LIBZIP_VERSION="${LIBZIP_VERSION:-1.12.1}"
LIBZIP_SHA256="${LIBZIP_SHA256:-c40062022a1963c80573d48f6070792297cecd7c6bffe3aefcac0d8b9bee8913}"
ICU_VERSION="${ICU_VERSION:-79.1}"
ICU_SHA256="${ICU_SHA256:-06fa63ecb521048f8082f12ad988f6b678d90cbd88aafce24cbc94902b191d99}"
ONIG_VERSION="${ONIG_VERSION:-6.9.10}"
ONIG_SHA256="${ONIG_SHA256:-2a5cfc5ae259e4e97f86b68dfffc152cdaffe94e2060b770cb827238d769fc05}"
PG_VERSION="${PG_VERSION:-19.0}"
PG_SHA256="${PG_SHA256:-a89fd70efbad6a08c7dbed8d4872e3af30170d9e5ca9dc7906523be95b4e692d}"
# mimalloc's source archive of a release, from its release assets (the
# release of a v3 version is tagged with it).
MIMALLOC_VERSION="${MIMALLOC_VERSION:-3.7.2}"
MIMALLOC_SHA256="${MIMALLOC_SHA256:-8be39ceb19198426d24cb9acaa42a79059c6e2d61098836e83e331bf99b3d696}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
case "$OUT" in /*) ;; *) OUT="$ROOT/$OUT" ;; esac
WORK="${WORK:-$(mktemp -d)}"
DEPS="$WORK/deps"
PHP_MINOR="$(echo "$PHP_VERSION" | cut -d. -f1,2)"
GLIBC=""
if getconf GNU_LIBC_VERSION >/dev/null 2>&1; then GLIBC=1; fi
if [ -n "$GLIBC" ]; then
  PREFIX="${PHP_PREFIX:-/opt/cairo/php$PHP_MINOR}"
else
  PREFIX="${PHP_PREFIX:-$WORK/php}"
fi
JOBS="$(nproc)"
mkdir -p "$DEPS"
[ -n "${STAGE:-}" ] || mkdir -p "$(dirname "$OUT")"

# PHP has faster code for what a CPU can do beyond x86-64's baseline (SHA-NI
# for SHA-256, SSSE3 and AVX2 for base64, SSE4.2 for crc32 and addslashes) and
# picks it when the process starts, where the compiler has
# __attribute__((target)). Its configure does not ask on musl: the rule is
# about the ifunc attribute, which musl has not, and it skips both questions.
# Without ifunc PHP sets function pointers at module startup, as it does on
# macOS, so the answer to the second question is all that is missing. Every
# file that reads PHP's headers must agree on it (some functions are pointers
# with it), so Cairo's C code gets the same flag below. x86-64 only: on arm64
# the switch changes nothing that was measured.
PHP_CPU_PATHS=""
if [ -z "$GLIBC" ] && [ "$(uname -m)" = x86_64 ] &&
  echo 'static __attribute__((target("ssse3"))) int f(void) { return 0; } int main(void) { return f(); }' |
  "${CC:-cc}" -Werror -x c -o /dev/null - 2>/dev/null; then
  PHP_CPU_PATHS="-DHAVE_FUNC_ATTRIBUTE_TARGET=1"
fi

# musl copies memory with a plain loop on x86-64, and PHP copies all the
# time: where musl is linked in, the binary brings its own memmove() and
# memcpy() (internal/sapi/memmove.c), which the linker then takes for every
# library in it. Not beside a shared glibc, which has a faster one, and not
# on arm64, where musl's is in assembly.
STATIC_MEMMOVE=""
if [ -z "$GLIBC" ] && [ "$(uname -m)" = x86_64 ]; then
  STATIC_MEMMOVE="-DCAIRO_STATIC_MEMMOVE"
fi

# Every library is linked statically, so pkg-config must list what each
# library needs in turn.
export PKG_CONFIG="pkg-config --static"
export PKG_CONFIG_PATH="$DEPS/lib/pkgconfig${PKG_CONFIG_PATH:+:$PKG_CONFIG_PATH}"

# Each library and PHP itself is built once per WORK: a marker file records
# what is installed, so a later run only builds Cairo.
built() { [ -e "$WORK/.built-$1" ]; }
mark() { touch "$WORK/.built-$1"; }

# PHP compiled for what its code does at run time, which takes two builds of
# it. The first counts (PHP_PGO=generate), the second is compiled with the
# counts of a run of the first (PHP_PGO_PROFILE). The flags are PHP's alone:
# the C libraries and Cairo's own code are compiled as ever. Counts are added
# atomically, because PHP's threads run the same code at once, and code that
# the training never ran is compiled for speed all the same
# (-fprofile-partial-training), not for size as code that is known to be cold.
# An object with no counts is no warning (the training runs a part of PHP),
# and counts that do not fit the code they are for are an error.
PGO_FLAGS=""
PGO_NAME=""
case "${PHP_PGO:-}" in
  "") ;;
  generate) PGO_FLAGS="-fprofile-generate=$WORK/pgo -fprofile-update=prefer-atomic" ;;
  *) echo "PHP_PGO=$PHP_PGO: generate is its one value (a profile is used with PHP_PGO_PROFILE)" >&2; exit 1 ;;
esac
if [ -n "${PHP_PGO_PROFILE:-}" ]; then
  [ -z "$PGO_FLAGS" ] || { echo "PHP_PGO=generate and PHP_PGO_PROFILE are two builds" >&2; exit 1; }
  PGO_FLAGS="-fprofile-use=$PHP_PGO_PROFILE -fprofile-partial-training -Wno-missing-profile -Werror=coverage-mismatch"
  PGO_NAME="${PHP_PGO_NAME:-$PHP_PGO_PROFILE}"
fi
# A profile's name goes to the linker as one word.
profile_name() { [[ "$1" =~ ^[A-Za-z0-9._/:@-]{1,255}$ ]]; }
if [ -n "$PGO_NAME" ] && ! profile_name "$PGO_NAME"; then
  echo "PHP_PGO_NAME: the profile needs a name of letters, digits and . _ / : @ -" >&2
  exit 1
fi

# Downloads the archive at $1 and unpacks it into $WORK, after checking it
# against the SHA-256 in $2 when there is one, and keeps it when $3 is keep.
# A server that answers with an error once is asked again (GitHub's release
# downloads did, and failed the build): into a file, because a retry into a
# pipe would send tar the first bytes twice.
fetch() {
  local archive="$WORK/${1##*/}"
  curl -fsSL --retry 5 --retry-delay 2 --retry-all-errors -o "$archive" "$1"
  if [ -n "${2:-}" ]; then
    local sum
    sum="$(sha256sum "$archive" | cut -d' ' -f1)"
    [ "$sum" = "$2" ] || { echo "$1 has SHA-256 $sum, expected $2" >&2; exit 1; }
  fi
  tar -xf "$archive" -C "$WORK"
  [ "${3:-}" = keep ] || rm -f "$archive"
}

# libcurl, built small: TLS through OpenSSL and zlib, nothing else (no LDAP,
# Kerberos, SSH or IDN), so the link does not drag in libraries most distros
# ship only as shared objects. Cairo's curl hook and ext/curl both use it.
if ! built curl; then
if [ -z "${CURL_SRC:-}" ]; then
  fetch "https://curl.se/download/curl-${CURL_VERSION}.tar.xz" "$CURL_SHA256"
  CURL_SRC="$WORK/curl-${CURL_VERSION}"
fi
(
  cd "$CURL_SRC"
  ./configure --prefix="$DEPS" --disable-shared --enable-static --with-pic \
    --with-openssl --with-zlib \
    --without-libpsl --without-libidn2 --without-nghttp2 --without-nghttp3 --without-ngtcp2 \
    --without-brotli --without-zstd --without-libssh2 --without-libssh \
    --without-gssapi --disable-ldap --disable-ldaps --disable-manual --disable-docs
  make -j"$JOBS"
  make install
)
mark curl
fi

# libzip for ext/zip, built the same way: Alpine ships it only as a shared
# library. Deflate through zlib only (no bzip2, xz, zstd or encryption).
if ! built libzip; then
if [ -z "${LIBZIP_SRC:-}" ]; then
  fetch "https://github.com/nih-at/libzip/releases/download/v${LIBZIP_VERSION}/libzip-${LIBZIP_VERSION}.tar.xz" "$LIBZIP_SHA256"
  LIBZIP_SRC="$WORK/libzip-${LIBZIP_VERSION}"
fi
cmake -S "$LIBZIP_SRC" -B "$WORK/libzip-build" -DCMAKE_INSTALL_PREFIX="$DEPS" -DCMAKE_INSTALL_LIBDIR=lib \
  -DCMAKE_BUILD_TYPE=Release -DCMAKE_POSITION_INDEPENDENT_CODE=ON -DBUILD_SHARED_LIBS=OFF \
  -DENABLE_BZIP2=OFF -DENABLE_LZMA=OFF -DENABLE_ZSTD=OFF \
  -DENABLE_OPENSSL=OFF -DENABLE_GNUTLS=OFF -DENABLE_MBEDTLS=OFF -DENABLE_COMMONCRYPTO=OFF -DENABLE_WINDOWS_CRYPTO=OFF \
  -DBUILD_TOOLS=OFF -DBUILD_REGRESS=OFF -DBUILD_OSSFUZZ=OFF -DBUILD_EXAMPLES=OFF -DBUILD_DOC=OFF
cmake --build "$WORK/libzip-build" -j"$JOBS"
cmake --install "$WORK/libzip-build"
mark libzip
fi

# libpq for pdo_pgsql, from PostgreSQL's sources: the client library alone,
# TLS through OpenSSL. libpq.a needs the -fPIC builds of PostgreSQL's common
# and port libraries (they have its encoding functions), while libpq.pc
# names the plain ones: those are replaced by them.
if ! built libpq; then
if [ -z "${PG_SRC:-}" ]; then
  fetch "https://ftp.postgresql.org/pub/source/v${PG_VERSION}/postgresql-${PG_VERSION}.tar.bz2" "$PG_SHA256"
  PG_SRC="$WORK/postgresql-${PG_VERSION}"
fi
(
  cd "$PG_SRC"
  CFLAGS="-O2 -fPIC" ./configure --prefix="$DEPS" --with-openssl \
    --without-readline --without-icu --without-zlib --without-zstd --without-lz4
  make -C src/interfaces/libpq -j"$JOBS"
  for dir in src/include src/common src/port src/interfaces/libpq; do
    make -C "$dir" install
  done
)
rm -f "$DEPS"/lib/libpq.so*
cp "$DEPS/lib/libpgcommon_shlib.a" "$DEPS/lib/libpgcommon.a"
cp "$DEPS/lib/libpgport_shlib.a" "$DEPS/lib/libpgport.a"
# PHP 8.3 links -lpq alone (it reads no libpq.pc): their objects go into
# libpq.a too, so that libpq.a needs nothing of PostgreSQL's besides.
(
  mkdir -p "$WORK/pq-objs/common" "$WORK/pq-objs/port"
  cd "$WORK/pq-objs/common" && ar x "$DEPS/lib/libpgcommon_shlib.a"
  cd "$WORK/pq-objs/port" && ar x "$DEPS/lib/libpgport_shlib.a"
  cd "$WORK/pq-objs" && ar q "$DEPS/lib/libpq.a" common/*.o port/*.o && ranlib "$DEPS/lib/libpq.a"
)
rm -rf "$WORK/pq-objs"
mark libpq
fi

# Oniguruma for mbstring. Debian ships it only as a shared library.
if [ -n "$GLIBC" ] && ! built onig; then
if [ -z "${ONIG_SRC:-}" ]; then
  fetch "https://github.com/kkos/oniguruma/releases/download/v${ONIG_VERSION}/onig-${ONIG_VERSION}.tar.gz" "$ONIG_SHA256"
  ONIG_SRC="$WORK/onig-${ONIG_VERSION}"
fi
cmake -S "$ONIG_SRC" -B "$WORK/onig-build" -DCMAKE_INSTALL_PREFIX="$DEPS" -DCMAKE_INSTALL_LIBDIR=lib \
  -DCMAKE_BUILD_TYPE=Release -DCMAKE_POSITION_INDEPENDENT_CODE=ON -DBUILD_SHARED_LIBS=OFF -DBUILD_TEST=OFF
cmake --build "$WORK/onig-build" -j"$JOBS"
cmake --install "$WORK/onig-build"
mark onig
fi

# ICU for ext/intl, with its locale data inside libicudata.a. Alpine ships
# the data as a separate .dat file, which a static binary would not find
# (NumberFormatter and friends then fail with "Constructor failed"). Debian's
# libicudata.a has its data, and its libxml2.a needs that ICU.
if [ -z "$GLIBC" ] && ! built icu; then
if [ -z "${ICU_SRC:-}" ]; then
  fetch "https://github.com/unicode-org/icu/releases/download/release-${ICU_VERSION}/icu4c-${ICU_VERSION}-sources.tgz" "$ICU_SHA256"
  ICU_SRC="$WORK/icu/source"
fi
(
  cd "$ICU_SRC"
  CFLAGS="-O2 -fPIC" CXXFLAGS="-O2 -fPIC" ./configure --prefix="$DEPS" \
    --enable-static --disable-shared --with-data-packaging=static \
    --disable-tests --disable-samples --disable-extras
  make -j"$JOBS"
  make install
)
mark icu
fi

# mimalloc in the place of musl's allocator, for every malloc() and free()
# of the binary (PHP's own memory comes from its zend_alloc, which maps its
# chunks itself; the rest is libraries', Go's calls into C and Cairo's
# messages between threads). musl's allocator takes one lock for all
# threads, takes many times longer for a small block, and maps and unmaps
# each block over a few KiB: a request made the server do that again and
# again. It is built as one object of mimalloc's own (src/static.c), which
# the link takes before libc, hardened (MI_SECURE=4: guard pages, encoded
# free lists, a check of each free), and it reads none of its options from
# the environment but those that only report (MI_SECURE_ENV). It asks for
# no huge pages for its own memory and gives memory back a page at a time
# (MI_NO_THP, MI_DEFAULT_ALLOW_THP=1): with them, a server kept 16 to 28 MB
# more than with musl's allocator, as huge pages that the kernel split and
# kept, and the code and opcache's memory are on huge pages all the same
# (hugecode.c, hugepages.c). The link checks that no part of musl's
# allocator was taken. C++'s new and delete
# stay libstdc++'s (MI_NO_OVERRIDE_CXX: they are in libstdc++.a too, which
# the link has for ICU), and those call malloc() and free(). mimalloc gives
# freed memory back only when Cairo asks it to (internal/core/alloc_trim.c),
# and the link checks that the binary has that call. Not beside a shared
# glibc, whose allocator has none of that cost.
STATIC_MALLOC=""
if [ -z "$GLIBC" ]; then STATIC_MALLOC="$DEPS/lib/mimalloc.o"; fi
if [ -n "$STATIC_MALLOC" ] && ! built "mimalloc-$MIMALLOC_VERSION"; then
  if [ -z "${MIMALLOC_SRC:-}" ]; then
    archive="mimalloc-v${MIMALLOC_VERSION}-source.tar.gz"
    fetch "https://github.com/microsoft/mimalloc/releases/download/v${MIMALLOC_VERSION}/$archive" "$MIMALLOC_SHA256" keep
    # The archive unpacks into a directory named after the commit.
    MIMALLOC_SRC="$WORK/$(tar -tzf "$WORK/$archive" | awk -F/ 'NR == 1 { print $1 }')"
    rm -f "$WORK/$archive"
  fi
  mkdir -p "$DEPS/lib"
  "${CC:-cc}" -O2 -DNDEBUG -DMI_SECURE=4 -DMI_SECURE_ENV=1 -DMI_NO_THP -DMI_DEFAULT_ALLOW_THP=1 -DMI_MALLOC_OVERRIDE=1 -DMI_NO_OVERRIDE_CXX -DMI_LIBC_MUSL=1 -fPIC -ftls-model=initial-exec \
    -fno-builtin-malloc -I"$MIMALLOC_SRC/include" -c "$MIMALLOC_SRC/src/static.c" -o "$STATIC_MALLOC"
  mark "mimalloc-$MIMALLOC_VERSION"
fi

if [ "${STAGE:-}" = libs ]; then
  # Keep only the installed libraries: what PHP is built with comes after
  # them, so a change of its extensions leaves this stage as it is.
  find "$WORK" -mindepth 1 -maxdepth 1 ! -name deps ! -name '.built-*' -exec rm -rf {} +
  echo "libraries built in $WORK"
  exit 0
fi

PHP_SHA256="${PHP_SHA256:-$(awk -v v="$PHP_VERSION" '$1 == v { print $2 }' "$ROOT/scripts/php-sha256")}"
# The archive of PHP's source stays in WORK: PHP's own extensions that the
# build leaves out are built from it for an app (PHP_EXT_LOCK).
PHP_ARCHIVE="$WORK/php-${PHP_VERSION}.tar.xz"
if ! built "php-$PHP_VERSION"; then
if [ -z "${PHP_SRC:-}" ]; then
  [ -n "$PHP_SHA256" ] || { echo "PHP $PHP_VERSION: no SHA-256 in scripts/php-sha256 (or PHP_SHA256)" >&2; exit 1; }
  # php.net's archive is the release's own file, where GitHub makes its
  # archive of a tag when it is asked for and promises no identical bytes.
  fetch "https://www.php.net/distributions/php-${PHP_VERSION}.tar.xz" "$PHP_SHA256" keep
  PHP_SRC="$WORK/php-${PHP_VERSION}"
fi
if [ -n "${PHP_PGO_PROFILE:-}" ]; then
  "$ROOT/scripts/pgo-check.sh" "$PHP_PGO_PROFILE" "$PHP_SRC"
fi

# Opcache. PHP 8.5 and later build it in on their own. Before 8.5 it can only
# be built as a shared extension (opcache.so), which a static binary cannot
# load, so it is patched to be built in, as static-php-cli does (the patches
# are its own: see third_party/NOTICES). Its JIT is left out there: with ZTS
# on musl it crashes on x86-64 before 8.5.
# The CLI is not needed, as the binary is PHP's command line itself, but from
# 8.6 the embed SAPI uses the CLI's sources and configure refuses
# --disable-cli with --enable-embed.
OPCACHE=""
NO_CLI="--disable-cli"
case "$PHP_MINOR" in
  8.3 | 8.4)
    if [ ! -e "$PHP_SRC/.cairo-static-opcache" ]; then
      patch -d "$PHP_SRC" -p1 < "$ROOT/scripts/php-patches/static-opcache-$PHP_MINOR.patch"
      touch "$PHP_SRC/.cairo-static-opcache"
      rm -f "$PHP_SRC/configure"   # it comes from the patched config.m4
    fi
    OPCACHE="--enable-opcache --disable-opcache-jit" ;;
  8.5) "$ROOT/scripts/patch-php.sh" "$PHP_SRC" ;;   # a repair of the JIT, which the two above leave out
  8.[6-9] | 9.*) "$ROOT/scripts/patch-php.sh" "$PHP_SRC"; NO_CLI="" ;;
  *) echo "PHP $PHP_VERSION: static builds need PHP 8.3 or later" >&2; exit 1 ;;
esac

# PHP 8.4 and newer find libpq through libpq.pc; 8.3 looks in a directory.
PDO_PGSQL="--with-pdo-pgsql"
[ "$PHP_MINOR" = 8.3 ] && PDO_PGSQL="--with-pdo-pgsql=$DEPS"

# The extensions of scripts/build-php.sh.
DEFAULT_EXTENSIONS="
  --enable-pdo --enable-mysqlnd --with-pdo-mysql=mysqlnd --with-mysqli=mysqlnd
  --with-pdo-sqlite --with-sqlite3
  --with-curl --with-openssl
  --enable-mbstring --enable-intl --with-sodium
  --with-zip --with-zlib --with-bz2 --with-gmp
  --enable-bcmath --enable-calendar --enable-exif --enable-sockets --enable-pcntl
  --enable-gd --with-jpeg --with-webp --with-freetype
  --with-iconv
  $PDO_PGSQL
  --without-readline --without-pgsql"
for entry in ${PECL_EXTENSIONS:-}; do
  pkg="${entry%%=*}"
  sum="${entry#*=}"
  name="${pkg%-*}"
  version="${pkg##*-}"
  case "$name:$version" in
    *[!a-z0-9_:.A-Za-z]* | :* | *: | "$pkg:$pkg") echo "PECL_EXTENSIONS: $entry is not name-version=sha256" >&2; exit 1 ;;
  esac
  if ! [[ "$sum" =~ ^[0-9a-f]{64}$ ]]; then
    echo "PECL_EXTENSIONS: $entry has no SHA-256 (name-version=sha256)" >&2
    exit 1
  fi
  if [ ! -d "$PHP_SRC/ext/$name" ]; then
    fetch "https://pecl.php.net/get/${pkg}.tgz" "$sum"
    mv "$WORK/$pkg" "$PHP_SRC/ext/$name"
    rm -f "$PHP_SRC/configure"   # buildconf finds the new extension's config.m4
  fi
done
(
  cd "$PHP_SRC"
  [ -x configure ] || ./buildconf --force
  # shellcheck disable=SC2086
  CPPFLAGS="${CPPFLAGS:+$CPPFLAGS }$PHP_CPU_PATHS" ./configure \
    --prefix="$PREFIX" \
    --enable-zts \
    --enable-embed=static \
    --disable-shared \
    $NO_CLI --disable-cgi --disable-phpdbg \
    $OPCACHE ${PHP_EXTENSIONS:-$DEFAULT_EXTENSIONS} ${EXTRA_EXTENSIONS:-}
  if [ -n "$PGO_FLAGS" ]; then
    # Behind PHP's own flags, where its Makefile has room for more, and not
    # through configure, whose test programs would count too. What configure
    # left in that room stays.
    if ! make -j"$JOBS" \
      EXTRA_CFLAGS="$(sed -n 's/^EXTRA_CFLAGS = //p' Makefile) $PGO_FLAGS" \
      EXTRA_CXXFLAGS="$(sed -n 's/^EXTRA_CXXFLAGS = //p' Makefile) $PGO_FLAGS"; then
      if [ -n "$PGO_NAME" ]; then
        # gcc's own words for it are "coverage mismatch" and "does not
        # match its profile data", somewhere in the output above.
        echo "PHP did not compile with the profile $PGO_NAME. If gcc says above that a function does not match its profile, the profile is of another build of this PHP (other options, patches or libraries): it needs a new one, or none" >&2
      fi
      exit 1
    fi
  else
    make -j"$JOBS"
  fi
  make install
  # PHP's zend_fcall_interrupt() (8.4 and newer) gives way to the binary's,
  # which PHP's own file then calls too (internal/core/request_memory.c):
  # --wrap below is for the calls from another file alone.
  objcopy --weaken-symbol=zend_fcall_interrupt "$PREFIX/lib/libphp.a"
  # The directory of shared extensions, which make install leaves out where
  # PHP has none: the kit below packs it, and an app's build in the builder
  # runs as a user that cannot make it.
  mkdir -p "$("$PREFIX/bin/php-config" --extension-dir)"
)
# What WORK says of its PHP from here on: that it counts, and for which
# compiler's second build, or which profile it was compiled with.
if [ "${PHP_PGO:-}" = generate ]; then
  mkdir -p "$WORK/pgo"
  "$ROOT/scripts/pgo-check.sh" --compiler > "$WORK/pgo/compiler"
elif [ -n "$PGO_NAME" ]; then
  echo "$PGO_NAME" > "$WORK/php-profile"
fi
mark "php-$PHP_VERSION"
elif [ "${PHP_PGO:-}" = generate ] && [ ! -f "$WORK/pgo/compiler" ]; then
  # PHP is compiled once in a WORK, and a build that asks for another PHP
  # than the one that is there would get that one without a word.
  echo "the PHP in $WORK does not count what it runs: PHP_PGO=generate needs a WORK of its own" >&2
  exit 1
elif [ -n "$PGO_NAME" ] && [ "$(cat "$WORK/php-profile" 2>/dev/null || true)" != "$PGO_NAME" ]; then
  echo "the PHP in $WORK was not compiled with the profile $PGO_NAME: PHP_PGO_PROFILE needs a WORK of its own" >&2
  exit 1
fi

# The flag is one that PHP's headers read, not an option of its configure:
# a PHP that stops reading it would lose the faster code without a word.
# (Counted, so that grep reads all of nm's output: a grep that leaves at its
# first match, as -q and one that writes to /dev/null do, ends nm with a
# signal, which pipefail counts as a failure.)
if [ -n "$PHP_CPU_PATHS" ] && [ "$(nm "$PREFIX/lib/libphp.a" 2>/dev/null | grep -c ' T php_base64_encode_ssse3$' || true)" = 0 ]; then
  echo "PHP $PHP_VERSION was built without its CPU-specific code ($PHP_CPU_PATHS had no effect)" >&2
  exit 1
fi

# libpq's calls to poll() go to cairo_libpq_poll(), which parks the fiber
# that waits for the server (internal/sapi/libpq_wait.c); nothing else in
# the binary is renamed. Only now: PHP's configure links test programs with
# libpq, which have no cairo_libpq_poll(). Once, where the archive still
# calls poll(): a build after it may be one of a user that cannot write the
# archive (the builder image's).
if [ "$(nm "$DEPS/lib/libpq.a" 2>/dev/null | grep -c ' U poll$' || true)" != 0 ]; then
  objcopy --redefine-sym poll=cairo_libpq_poll "$DEPS/lib/libpq.a"
fi

if [ "${STAGE:-}" = php ]; then
  # Keep only what the Go build links: the installed libraries and PHP, and
  # PHP's source for the extensions an app adds. And what a profile's build
  # left: where the counts go, or which profile PHP was compiled with.
  find "$WORK" -mindepth 1 -maxdepth 1 ! -name deps ! -name php ! -name '.built-*' \
    ! -name "php-$PHP_VERSION.tar.xz" ! -name pgo ! -name php-profile -exec rm -rf {} +
  echo "libraries and PHP $PHP_VERSION built in $WORK"
  exit 0
fi

# Splits library flags into those linked in ($static) and glibc's own, which
# stay shared ($shared).
split_glibc() {
  local flag
  for flag in "$@"; do
    case "$flag" in
      -lc | -lm | -ldl | -lrt | -lpthread | -lresolv | -lutil | -lcrypt | -pthread) shared="$shared $flag" ;;
      *) static="$static $flag" ;;
    esac
  done
}

PHP_CONFIG="$PREFIX/bin/php-config"
export CGO_ENABLED=1
# PHP's headers are at the same path for every PHP version, and Go's build
# cache does not see them change: the version in the flags keeps a build for
# one PHP from linking the cgo code that was compiled against another's.
export CGO_CFLAGS="$($PHP_CONFIG --includes) -I$DEPS/include -DCAIRO_PHP_VERNUM=$($PHP_CONFIG --vernum) -DCAIRO_STATIC_CURL -DCAIRO_STATIC_LIBPQ -DCAIRO_STATIC_PHP -DZEND_ENABLE_STATIC_TSRMLS_CACHE=1 $PHP_CPU_PATHS $STATIC_MEMMOVE"
# libphp.a first, then what it needs. The group lets the linker go back and
# forth between libraries that need each other. ext/intl is C++.
# Cairo's curl hook takes over two libcurl functions by renaming calls to
# them (see internal/sapi/curl_hook.c), and the statements that PostgreSQL
# keeps for a connection three of libpq's (internal/sapi/pgsql_kept.c).
# shellcheck disable=SC2046
LIBS="-lphp $($PHP_CONFIG --libs) $(pkg-config --libs libcurl libzip)"
WRAP="-Wl,--wrap=curl_easy_perform -Wl,--wrap=curl_multi_wait -Wl,--wrap=curl_easy_cleanup -L$PREFIX/lib -L$DEPS/lib"
WRAP="$WRAP -Wl,--wrap=PQexecParams -Wl,--wrap=PQfinish -Wl,--wrap=PQreset"
# And two of PHP's own: internal/core/request_memory.c, executed_line.c.
WRAP="$WRAP -Wl,--wrap=zend_handle_delayed_oom -Wl,--wrap=zend_get_executed_lineno"
if [ -z "$GLIBC" ]; then
  # The calls that wait inside libc are taken over the same way where libc
  # is linked in (see internal/sapi/nonblock_libc.c).
  WRAP="$WRAP -Wl,--wrap=res_search -Wl,--wrap=getnameinfo"
  export CGO_LDFLAGS="$WRAP -Wl,--start-group $LIBS -Wl,--end-group -lstdc++ -lm"
  EXTLDFLAGS="-static $STATIC_MALLOC -Wl,-Map=$WORK/cairo.map"
  # What cairo-ext compares the symbols of an extension with: all of it.
  EXT_CHECK_LIBS="-L$PREFIX/lib -L$DEPS/lib $LIBS -lstdc++ -lm -lc"
  EXT_CHECK_SHARED=""
else
  # Every library is linked in but glibc's own, which stay shared: a program
  # that links glibc statically cannot load an extension either. The
  # distro's .so files sit next to its .a files, so -Bstatic picks the
  # archives. --export-dynamic lets an extension find PHP's functions.
  static="" shared=""
  # shellcheck disable=SC2086
  split_glibc $LIBS
  export CGO_LDFLAGS="$WRAP -Wl,-Bstatic -Wl,--start-group $static -l:libstdc++.a -Wl,--end-group -Wl,-Bdynamic $shared -lm"
  EXTLDFLAGS="-Wl,--export-dynamic -static-libgcc"
  EXT_CHECK_LIBS="-L$PREFIX/lib -L$DEPS/lib $static -l:libstdc++.a -l:libc_nonshared.a"
  EXT_CHECK_SHARED="libc.so.6 libm.so.6 libresolv.so.2 libcrypt.so.1"
fi

cd "$ROOT"
if [ -n "$STATIC_MEMMOVE" ]; then
  # The routine must call nothing: a compiler that made a call of memcpy()
  # of one of its loops would have it call itself.
  "${CC:-cc}" -O2 "$STATIC_MEMMOVE" -c internal/sapi/memmove.c -o "$WORK/memmove.o"
  if [ -n "$(nm -u "$WORK/memmove.o")" ]; then
    echo "internal/sapi/memmove.c calls out: $(nm -u "$WORK/memmove.o" | tr -s ' \n' ' ')" >&2
    exit 1
  fi
fi
# The struct layouts that Cairo copied from PHP's extensions are this PHP's
# (internal/sapi/copied_layouts.h): compared with PHP's own headers, from
# its source where this build has it and else from the archive that stays
# in WORK. Not left to the PHP stage, which a change of the copies does not
# build again.
layouts="$PHP_ARCHIVE"
if [ -d "${PHP_SRC:-}" ]; then layouts="$PHP_SRC"; fi
scripts/check-layouts.sh "$PHP_CONFIG" "$layouts" -I"$DEPS/include" -I"$DEPS/include/libxml2"
TAGS="netgo,osusergo"
# A PHP that counts needs gcc's counting library, and a binary that writes the
# counts as it ends (cmd/cairo/pgo_generate.go): a process that Go ends runs
# none of libc's exit handlers, which is where gcc has them written.
if [ "${PHP_PGO:-}" = generate ]; then
  TAGS="$TAGS,pgo_generate"
  EXTLDFLAGS="$EXTLDFLAGS -Wl,-u,__gcov_dump -lgcov"
elif [ -f "$WORK/pgo/compiler" ]; then
  echo "the PHP in $WORK counts what it runs (PHP_PGO=generate): its binary is for the training run alone" >&2
  exit 1
fi
# The profile that the PHP in WORK was compiled with, for `cairo version`.
PHP_PROFILE="$(cat "$WORK/php-profile" 2>/dev/null || true)"
if [ -n "$PHP_PROFILE" ] && ! profile_name "$PHP_PROFILE"; then
  echo "$WORK/php-profile does not name a profile" >&2
  exit 1
fi

# What a fetch (STAGE=fetch) was made for. A build of the same inputs in the
# same WORK after it does nothing that needs the network: the modules are in
# go.mod and Go's cache, the crates in cargo's, the sources of the extensions
# in WORK, and the look for vulnerabilities was made.
fetch_key() {
  printf '%s\n' "php $PHP_VERSION" "modules ${GO_MODULES:-}" "rust ${RUST_MODULE:-}" \
    "check ${GO_VULNCHECK:-}"
  if [ -n "${PHP_EXT_LOCK:-}" ]; then sha256sum < "$PHP_EXT_LOCK"; fi
  if [ -n "${RUST_MODULE:-}" ]; then sha256sum < "$RUST_MODULE/Cargo.lock"; fi
}
FETCHED=""
if [ "${STAGE:-}" != fetch ] && [ -f "$WORK/fetched" ] && [ "$(cat "$WORK/fetched")" = "$(fetch_key)" ]; then
  FETCHED=1
  # Nothing is looked up again: what was not fetched fails at once.
  export GOPROXY=off CARGO_NET_OFFLINE=true
fi

# scripts/cairo-ext builds the extensions: the builder image has it built.
EXT_TOOL="$(command -v cairo-ext || true)"
if [ -n "${PHP_EXT_LOCK:-}" ] && [ -z "$EXT_TOOL" ]; then
  EXT_TOOL="$WORK/ext/cairo-ext"
  mkdir -p "$WORK/ext"
  CGO_ENABLED=0 go build -trimpath -o "$EXT_TOOL" ./scripts/cairo-ext
fi

if [ -n "${GO_MODULES:-}" ]; then
  # A module's go.mod cannot make the build fetch another Go.
  export GOTOOLCHAIN=local
  if [ -z "$FETCHED" ]; then
    # Split at spaces and nothing more: no pattern in a value is expanded.
    read -r -a modules <<< "$GO_MODULES"
    go run ./scripts/go-modules "${modules[@]}"
  fi
fi
if [ -n "${RUST_MODULE:-}" ]; then
  # cmd/cairo/rust.go links the library, which is built below.
  TAGS="$TAGS,rust"
  export CGO_LDFLAGS="$CGO_LDFLAGS -L$WORK/rust"
  if [ -z "$GLIBC" ]; then
    # A function that waits runs on a thread of Go's, and musl gives a
    # thread 128 KiB of stack unless the program asks for more: 8 MiB, as
    # glibc does. And a static link leaves out the header by which the
    # unwinder finds a frame unless it is asked for: without it a panic is
    # not caught and ends the process.
    EXTLDFLAGS="$EXTLDFLAGS -Wl,-z,stack-size=8388608 -Wl,--eh-frame-hdr"
  fi
fi
# What a look for known vulnerabilities came to: $3 is the status with
# which the tool says that it found some.
looked() {
  local tool="$1" status="$2" found="$3"
  if [ "$status" != 0 ] && [ "$GO_VULNCHECK" = strict ]; then
    echo "$tool found a known vulnerability, or could not look for one (status $status): nothing was built" >&2
    exit 1
  fi
  case "$status" in
    0) ;;
    "$found") echo "$tool found the vulnerabilities above; the build goes on (--strict would stop it)" >&2 ;;
    *) echo "$tool could not look for known vulnerabilities (status $status); the build goes on" >&2 ;;
  esac
}
if [ -n "${GO_VULNCHECK:-}" ] && [ -z "$FETCHED" ]; then
  # The version of the Makefile's vuln target, built with this Go. Without
  # the linker flags, which are the binary's: the tool itself would be
  # linked with them (--wrap of functions it calls), and reading the
  # source needs only the compiler's.
  status=0
  CGO_LDFLAGS="" GOTOOLCHAIN="$(go env GOVERSION)" go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 -tags "$TAGS" ./cmd/cairo || status=$?
  looked govulncheck "$status" 3
  if [ -n "${RUST_MODULE:-}" ]; then
    # Before cargo builds, which runs the build scripts of the crates. The
    # database is the user's own, not in CARGO_HOME, which the image's users
    # share: cargo audit reads no remote of a clone that another user owns,
    # so root (who runs the image whole) could not update the builder's.
    status=0
    cargo audit --db "$HOME/.cargo/advisory-db" --file "$RUST_MODULE/Cargo.lock" || status=$?
    looked "cargo audit" "$status" 1
  fi
fi
if [ -n "${PHP_EXT_LOCK:-}" ] && [ -z "$FETCHED" ]; then
  if [ ! -f "$WORK/php-modules.txt" ]; then
    echo "PHP_EXT_LOCK: no $WORK/php-modules.txt: build once without extensions in this WORK, whose modules it lists" >&2
    exit 1
  fi
  rm -rf "$WORK/ext/src"
  mkdir -p "$WORK/ext"
  strict=""
  if [ "${GO_VULNCHECK:-}" = strict ]; then strict=-strict; fi
  # The one step of the extensions with the network: no code of theirs runs.
  CAIRO_PHP_VERSION="$PHP_VERSION" "$EXT_TOOL" fetch -lock "$PHP_EXT_LOCK" -out "$WORK/ext/src" \
    -builtin "$WORK/php-modules.txt" -php-archive "$PHP_ARCHIVE" -php-sha256 "$PHP_SHA256" ${strict:+"$strict"}
fi
if [ "${STAGE:-}" = fetch ]; then
  if [ -n "${RUST_MODULE:-}" ]; then
    cargo fetch --locked --manifest-path "$RUST_MODULE/Cargo.toml"
  fi
  fetch_key > "$WORK/fetched"
  echo "what the build needs from the network is in $WORK and Go's and cargo's caches"
  exit 0
fi
if [ -n "${RUST_MODULE:-}" ]; then
  scripts/rust-lib.sh "$RUST_MODULE" "$WORK/rust"
fi
EXT_PROVENANCE=""
if [ -n "${PHP_EXT_LOCK:-}" ]; then
  rm -rf "$WORK/ext/build"
  CC="${CC:-cc}" PHP_CPU_PATHS="$PHP_CPU_PATHS" CAIRO_PHP_VERSION="$PHP_VERSION" "$EXT_TOOL" build \
    -lock "$PHP_EXT_LOCK" -src "$WORK/ext/src" -work "$WORK/ext/build" -php-config "$PHP_CONFIG" \
    -libs "$EXT_CHECK_LIBS" -shared "$EXT_CHECK_SHARED"
  link="$WORK/ext/build/link"
  read -r ext_objects < "$link/objects"
  read -r ext_libs < "$link/libraries"
  read -r EXT_PROVENANCE < "$link/provenance"
  # The extensions' archives whole, after everything else, then the
  # libraries again for what only they need: no Go package is compiled
  # again, as it would be for a change of CGO_LDFLAGS.
  if [ -z "$GLIBC" ]; then
    EXTLDFLAGS="$EXTLDFLAGS $ext_objects -Wl,--start-group $ext_libs $LIBS -Wl,--end-group -lstdc++ -lm"
  else
    static="" shared=""
    # shellcheck disable=SC2086
    split_glibc $ext_libs $LIBS
    EXTLDFLAGS="$EXTLDFLAGS $ext_objects -Wl,-Bstatic -Wl,--start-group $static -l:libstdc++.a -Wl,--end-group -Wl,-Bdynamic $shared -lm"
  fi
fi
go build -trimpath -tags "$TAGS" \
  -ldflags "-s -w -X main.version=${CAIRO_VERSION:-dev} -X main.extensions=$EXT_PROVENANCE -X main.phpProfile=$PHP_PROFILE -linkmode external -extldflags '$EXTLDFLAGS'" \
  -o "$OUT" ./cmd/cairo
echo "cairo ${CAIRO_VERSION:-dev} with PHP $PHP_VERSION: $OUT"
# A PHP that counts is for the training run alone. Its binary says so in the
# messages of gcc's counting library, which no other binary has: one that was
# linked with such a PHP by a build that did not ask for it is not kept.
if [ "${PHP_PGO:-}" != generate ] && [ "$(grep -c -a 'profiling:' "$OUT" || true)" != 0 ]; then
  echo "$OUT counts what PHP runs: the PHP in $WORK was compiled with PHP_PGO=generate" >&2
  rm -f "$OUT"
  exit 1
fi
if [ -n "${RUST_MODULE:-}" ]; then
  # A library built on the crate of another release of Cairo stops the
  # binary when it starts: better here than on a server.
  "$OUT" funcs > /dev/null
fi
if [ -n "${PHP_EXT_LOCK:-}" ]; then
  # The binary lists the extensions under their names and no other module
  # more, says what each was built from, and serves with them on threads.
  "$EXT_TOOL" prove -lock "$PHP_EXT_LOCK" -bin "$OUT" -builtin "$WORK/php-modules.txt"
else
  # What a build with PHP_EXT_LOCK compares its binary with.
  "$OUT" php -n -m > "$WORK/php-modules.txt"
fi

# The linker lists each member it took from an archive: libc's own routine
# among them means the binary's was not linked, and nothing else would tell.
if [ -n "$STATIC_MEMMOVE" ] && [ "$(grep -c 'libc\.a(mem\(cpy\|move\)\.' "$WORK/cairo.map" || true)" != 0 ]; then
  echo "the binary copies with libc's memcpy(): internal/sapi/memmove.c is not in it" >&2
  exit 1
fi
# The same for the allocator: a part of musl's beside mimalloc would give
# memory that the other one frees.
musl_malloc='libc\.a(\(malloc\|free\|calloc\|libc_calloc\|lite_malloc\|realloc\|reallocarray\|aligned_alloc\|memalign\|posix_memalign\|valloc\|malloc_usable_size\|donate\|replaced\)\.'
if [ -n "$STATIC_MALLOC" ] && [ "$(grep -c "$musl_malloc" "$WORK/cairo.map" || true)" != 0 ]; then
  echo "the binary has musl's allocator beside mimalloc: $(grep -o "$musl_malloc[a-z]*)" "$WORK/cairo.map" | sort -u | tr '\n' ' ')" >&2
  exit 1
fi
# mimalloc gives freed memory back to the system only when Cairo asks it
# to, with mi_collect() (internal/core/alloc_trim.c), which the binary
# references weakly: a mimalloc without that name would link and never
# give anything back.
if [ -n "$STATIC_MALLOC" ] && ! grep -Eq '^[[:space:]]+0x[0-9a-f]+[[:space:]]+mi_collect$' "$WORK/cairo.map"; then
  echo "the binary has no mi_collect: mimalloc would keep the memory that threads freed" >&2
  exit 1
fi

if [ -n "$GLIBC" ]; then
  # What phpize needs to build an extension for this PHP, at the paths it
  # was built with: unpacked in /, `$PREFIX/bin/phpize` works there.
  EXT_DIR="$($PHP_CONFIG --extension-dir)"
  mkdir -p "$EXT_DIR"
  tar -czf "$OUT-dev.tar.gz" -C / "${PREFIX#/}/bin/php-config" "${PREFIX#/}/bin/phpize" \
    "${PREFIX#/}/include/php" "${PREFIX#/}/lib/php/build" "${EXT_DIR#/}"
  echo "the headers and phpize of PHP $PHP_VERSION for extensions: $OUT-dev.tar.gz"
fi

if [ "${PHP_PGO:-}" = generate ]; then
  # The build ran code that counts: PHP's own build runs its command line
  # where it has one, and the binary was run above. A profile is of the
  # training run and of nothing else.
  find "$WORK/pgo" -name '*.gcda' -delete
  echo "$OUT counts what PHP runs, into $WORK/pgo: scripts/pgo-train trains it"
fi
