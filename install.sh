#!/usr/bin/env bash
# Installs the cairo release binary for this machine:
#   curl -fsSL https://raw.githubusercontent.com/cairophp/cairo/main/install.sh | bash
# CAIRO_VERSION picks a release (default: the latest), CAIRO_PHP the PHP
# version inside it, such as 8.4 (default: the newest the release has), and
# CAIRO_INSTALL_DIR where it goes (default: /usr/local/bin), and CAIRO_LIBC=gnu
# the glibc binary, which loads extensions, with the kit to build them
# unpacked in /opt/cairo. The downloads are checked against the release's
# SHA256SUMS before anything is installed, and against the release's
# attestation: built by cairophp/cairo's release workflow, at the commit of
# the release's tag. That check needs GitHub's CLI (gh), installed, signed in
# and new enough to have "gh attestation verify --source-digest"; without it
# the script says so and goes by SHA256SUMS. The releases up
# to 0.18.0 have no attestation: each installs only with the SHA256SUMS it was
# published with, whose SHA-256 is below. Any other release has an
# attestation, so one that shows none is refused.
# CAIRO_REQUIRE_ATTESTATION=1 installs nothing that was not checked so, and
# =0 also installs a release whose attestation is missing.
set -euo pipefail

version="${CAIRO_VERSION:-latest}"
php="${CAIRO_PHP:-}"
dir="${CAIRO_INSTALL_DIR:-/usr/local/bin}"
case "${CAIRO_LIBC:-}" in
    "") libc="" ;;
    gnu) libc="-gnu" ;;
    *) echo "CAIRO_LIBC is gnu or unset, not $CAIRO_LIBC" >&2; exit 1 ;;
esac
case "$php" in
    "" | [0-9].[0-9] | [0-9].[0-9][0-9]) ;;
    *) echo "CAIRO_PHP is a PHP version such as 8.4, not $php" >&2; exit 1 ;;
esac

if [ "$(uname -s)" != "Linux" ]; then
    echo "cairo runs on Linux only; on macOS and Windows use the Docker image ghcr.io/cairophp/cairo" >&2
    exit 1
fi
case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) echo "cairo has no release binary for $(uname -m)" >&2; exit 1 ;;
esac

releases="https://github.com/cairophp/cairo/releases"
# The release's tag first, so that every file is that release's.
if [ "$version" = "latest" ]; then
    version="$(curl -fsSLI --proto '=https' --tlsv1.2 -o /dev/null -w '%{url_effective}' "$releases/latest")"
    version="${version##*/}"
fi
case "$version" in
    "" | *[!0-9A-Za-z.-]*) echo "$version is no release of cairophp/cairo" >&2; exit 1 ;;
    v[0-9]*) ;;
    *) echo "$version is no release of cairophp/cairo (a release is named as v0.18.0)" >&2; exit 1 ;;
esac
url="$releases/download/$version"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
bin="cairo${php:+-php$php}-linux-$arch$libc"
files="$bin"
if [ -n "$libc" ]; then files="$bin $bin-dev.tar.gz"; fi
for file in $files; do
    curl -fsSL --proto '=https' --tlsv1.2 -o "$tmp/$file" "$url/$file" || {
        echo "release $version has no $file${php:+ (PHP $php)}; nothing was installed" >&2
        exit 1
    }
done
curl -fsSL --proto '=https' --tlsv1.2 -o "$tmp/SHA256SUMS" "$url/SHA256SUMS"
(cd "$tmp" && sha256sum --check --ignore-missing --status SHA256SUMS) || {
    echo "a checksum of $files does not match SHA256SUMS; nothing was installed" >&2
    exit 1
}
# --ignore-missing also passes when the file is not listed at all.
for file in $files; do
    grep -q " $file\$" "$tmp/SHA256SUMS" || {
        echo "SHA256SUMS does not list $file; nothing was installed" >&2
        exit 1
    }
done

# Who built them. The releases up to 0.18.0 are from before attestations and
# have none: each is one of these, with the SHA-256 of the SHA256SUMS that its
# release workflow published, and installs only with that SHA256SUMS. Every
# other release has its own attestation: where it is missing it was taken
# away, which is refused as an attestation that does not vouch is. A check
# that cannot be made here (no gh) is said.
before_attestations="
v0.1.1 610151bd5410aaf9b2e05020d4738f209f8aa48ff51dd803248a726bf3ae40e2
v0.2.0 2e9014608ddcca5a7fd3d483f99d2a9363cc1842c299b7910e0b85c956a11989
v0.3.0 b59cdb1ee2d0bf364c884bef862943b66a208c5f3417cf389234f72c70c7d8b4
v0.4.0 b64c4ca4859a208a7a3922528d0f8c8d86ad10b5fff1aedad5c48cc1d62d9a57
v0.5.0 93f50af5b4d8c81c4df5c1ebaa0c65d3610b308b6994d0976e994a0ff23930bd
v0.6.0 e110e350c20baba3225e40db1da308d0ca71e82996f64c3ce3235b2e87a86f68
v0.7.0 77a363e48028a92ae434b733ed55b89265545c4be528d4defaf347a76bea72d0
v0.8.0 1f150fdbca8481f0ecec6387413133c780773d80d968621d6bf84e6f0bcdecbd
v0.8.1 2a64de6b7ee5e84219f7576e8816036f5cbe7600675e54d52c37fb3a69baaa22
v0.9.0 cba95f888ff637eb0c5d21be0cebcccd6c02a8907948a3683fe07ab102aa5e1d
v0.10.0 c3d01f326d6d92b1004b9eafc55111de448962722145723577e4dfd110c97343
v0.11.0 faa9d628b8c5b22d665243bc93edeca22eb222e182954a402a9b40edb0c8571d
v0.12.0 4ada6efbe4f5fef2141f666028d72b1ee1c2c1d61b615efbd473b58f72fc8fa4
v0.12.1 c75c2d62a7b843da2d7d6c5c8bda5f3167b0318b81c8d0a55252509d7cc66a5d
v0.13.0 cf2392ed6d396881dc1b3e72967b84dcbfdbe4b3c4f60cb5d7c8357575957ffb
v0.13.1 fdd891b20c314b7aa79c690f4d0d6d23ee16b32ac17d8e555b9bf4c45c501afd
v0.13.2 235072b126941aa9848ab050bc6b11d1865f72e424da3d30cc2da698d3ef34d2
v0.13.3 bcb71399cbce3f3a4ab2f7fe36eb05878a7b2881fd0388eec54e042e46197aff
v0.13.4 ca1cd082c18f856db40c22eb643adc9703109cfa5d6725dea54b970e382716b6
v0.14.0 f9c58dfd636be7d7480d23ae09ff00e6216412c335412aa285d230494549692a
v0.15.0 3dc49ff4cc9d3c1ed165fd1167277f50623062035393dce2929f3d93a0dc760f
v0.15.1 b8c89d78c13062114d17fe297d88a05648c24235baee0e83367f5bcd99254f8c
v0.15.2 28f35a00665719ea985a5f75230de86f83cce5fcb7d0fbcc0be0534ae14e5944
v0.15.3 be39ecf1351b8c0f9456f7c8a44f2391aa365d777591c6034001096e0e8a8b0d
v0.15.4 16dd766aef9e413efdf6542fab81d5bbd4a4fb6f64e341548731d2fd32a9bc80
v0.16.0 760c2a9a456d0ae3fe21873cc198aab8b6be292a21d2bb0b548034cc9f57df77
v0.16.1 1ebe8a17282fd6ab38612ccf29ec6290a9ec90855f24ee80dd1ebace61dd23b4
v0.17.0 0b64bcd97998e27226090a967fea334e5c0df26a1b70597c5df62ec28b2f6859
v0.18.0 1cfe13870d0b73213d40218d9b58e314f69eb3dbdf8354e80d7e7b768b299cde
"
require="${CAIRO_REQUIRE_ATTESTATION:-}"
pinned="$(printf '%s\n' "$before_attestations" | awk -v v="$version" '$1 == v { print $2 }')"
attested=1
if [ -n "$pinned" ]; then
    if [ "$(sha256sum "$tmp/SHA256SUMS" | cut -d' ' -f1)" != "$pinned" ]; then
        echo "SHA256SUMS of $version is not the one it was released with; nothing was installed" >&2
        exit 1
    fi
    attested=""
fi
unchecked() {
    if [ "$require" = 1 ]; then
        echo "$files $1, and CAIRO_REQUIRE_ATTESTATION=1 refuses it; nothing was installed" >&2
        exit 1
    fi
    echo "warning: $files $1: checked by SHA256SUMS alone" >&2
}
# A gh from before "gh attestation", or before its --source-digest, cannot
# make the check: that is a check not made, not an attestation that fails.
can_verify() {
    case "$(gh attestation verify --help 2>/dev/null)" in
        *--source-digest*) return 0 ;;
    esac
    return 1
}
code="$(curl -sSL --proto '=https' --tlsv1.2 -o "$tmp/attestation.sigstore.json" -w '%{http_code}' "$url/attestation.sigstore.json" 2>/dev/null)" || code=000
if [ "$code" = 404 ] && [ -n "$attested" ] && [ "$require" != 0 ]; then
    echo "$files of $version has no attestation, and only the releases up to 0.18.0 are without one; nothing was installed (CAIRO_REQUIRE_ATTESTATION=0 installs it by SHA256SUMS alone)" >&2
    exit 1
elif [ "$code" = 404 ] && [ -z "$attested" ]; then
    unchecked "is from before attestations"
elif [ "$code" = 404 ]; then
    unchecked "has no attestation"
elif [ "$code" != 200 ]; then
    unchecked "could not be checked (its attestation could not be downloaded)"
elif ! command -v gh >/dev/null 2>&1; then
    unchecked "could not be checked (install GitHub's CLI, gh, to check it)"
elif ! gh auth status >/dev/null 2>&1; then
    unchecked "could not be checked (gh is not signed in: gh auth login)"
elif ! can_verify; then
    unchecked "could not be checked (this gh is too old to check an attestation: update it)"
elif ! commit="$(gh api "repos/cairophp/cairo/commits/tags/$version" --jq .sha 2>/dev/null)" || [ "${#commit}" != 40 ]; then
    unchecked "could not be checked (the commit of $version could not be read)"
else
    # The workflow vouched for every release it made: --source-digest is
    # what makes this attestation the one of this release.
    for file in $files; do
        gh attestation verify "$tmp/$file" --bundle "$tmp/attestation.sigstore.json" --repo cairophp/cairo \
            --signer-workflow cairophp/cairo/.github/workflows/release.yml --source-digest "$commit" >"$tmp/verify.log" 2>&1 || {
            cat "$tmp/verify.log" >&2
            echo "$file is not vouched for by the attestation of $version; nothing was installed" >&2
            exit 1
        }
    done
fi

# kit_prefix prints the one folder that every member of the kit is in,
# opt/cairo/phpA.B/, or fails: for a member elsewhere, a .. in a name, and
# for anything but a plain file or folder (a link, a device) or a mode bit
# beyond read, write and execute (setuid).
kit_prefix() {
    local names modes prefix
    names="$(tar -tzf "$1")" || return 1
    modes="$(tar -tvzf "$1" | cut -c1-10)" || return 1
    prefix="$(printf '%s' "${names%%$'\n'*}" | cut -d/ -f1-3)/"
    case "$prefix" in
        opt/cairo/php[0-9].[0-9]/ | opt/cairo/php[0-9].[0-9][0-9]/) ;;
        *) return 1 ;;
    esac
    printf '%s\n' "$names" | awk -v p="$prefix" '
        index($0, p) != 1 && $0 != substr(p, 1, length(p) - 1) { bad = 1 }
        $0 ~ /(^|\/)\.\.(\/|$)/ { bad = 1 }
        END { exit bad }' || return 1
    printf '%s\n' "$modes" | awk '$0 !~ /^[-d][-r][-w][-x][-r][-w][-x][-r][-w][-x]$/ { bad = 1 } END { exit bad }' || return 1
    printf '%s' "$prefix"
}

if [ -w "$dir" ]; then
    install -m 755 "$tmp/$bin" "$dir/cairo"
else
    echo "installing to $dir needs root"
    sudo install -m 755 "$tmp/$bin" "$dir/cairo"
fi
if [ -n "$libc" ]; then
    # The kit's paths are the ones its PHP was built with: one folder,
    # /opt/cairo/phpA.B. It is unpacked only when each of its members is a
    # plain file or folder in there, with no owner of the archive's, and
    # its modes under a umask of 022 whatever the caller's is: every user
    # reads the headers and runs the tools, and only root writes them.
    kit="$tmp/$bin-dev.tar.gz"
    prefix="$(kit_prefix "$kit")" || {
        echo "$bin-dev.tar.gz holds more than PHP's folder under /opt/cairo; nothing of it was unpacked" >&2
        exit 1
    }
    unpack=(sh -c 'umask 022 && exec tar -C / --no-same-owner --no-same-permissions -xzf "$1" "$2"' sh "$kit" "$prefix")
    if [ -w / ]; then "${unpack[@]}"; else sudo "${unpack[@]}"; fi
fi
"$dir/cairo" version
