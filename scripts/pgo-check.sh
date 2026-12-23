#!/usr/bin/env bash
# Checks a profile of PHP's code before PHP is compiled with it
# (scripts/build-static.sh, PHP_PGO_PROFILE):
#
#   scripts/pgo-check.sh PROFILE PHP_SRC
#
# PROFILE is the directory of counts that a counting build of PHP left
# (PHP_PGO=generate) and PHP_SRC the directory that PHP is about to be
# compiled in. gcc takes a profile without an error in two cases where it does
# nothing with it, and a release would then ship a PHP compiled as if it had
# none: counts that another gcc wrote are passed over with a warning, and
# counts of objects at another path (another PHP version, another build
# directory) are never looked for, because gcc names each file of counts by
# the whole path of its object. Both stop the build here. Counts of code that
# has changed since are gcc's own error (-Werror=coverage-mismatch).
#
#   scripts/pgo-check.sh --compiler
#
# prints what a profile says of its compiler: its file `compiler`, which the
# counting build writes with this.
set -euo pipefail

usage="usage: pgo-check.sh PROFILE PHP_SRC | --compiler"

compiler() {
	local machine version
	machine="$("${CC:-cc}" -dumpmachine)"
	version="$("${CC:-cc}" -dumpfullversion)"
	echo "$machine $version"
}

if [ "${1:-}" = --compiler ]; then
	compiler
	exit 0
fi
profile="${1:?$usage}"
src="${2:?$usage}"
fail() {
	echo "pgo-check: $profile: $1" >&2
	exit 1
}

[ -d "$profile" ] || fail "not a directory"
[ -f "$profile/compiler" ] || fail "no file named compiler: not what a counting build leaves (PHP_PGO=generate)"
made_with="$(head -c 200 "$profile/compiler" | head -n 1)"
this="$(compiler)"
[ "$made_with" = "$this" ] ||
	fail "its counts are of the compiler '$made_with' and this build compiles with '$this': gcc would pass them over"

# The path as make will have it, which is the one gcc names the counts by:
# those of /work/php-8.6.1/Zend/zend_execute.o are in
# #work#php-8.6.1#Zend#zend_execute.gcda.
src="$(cd "$src" && pwd)"
prefix="${src//\//#}#"
counts=0
while IFS= read -r -d '' path; do
	name="${path##*/}"
	case "$name" in
		compiler) ;;
		"$prefix"*.gcda) counts=$((counts + 1)) ;;
		*) fail "$name is no count of an object in $src: the profile is of another PHP, or of a build in another directory" ;;
	esac
done < <(find "$profile" -mindepth 1 -maxdepth 1 -print0)
[ "$counts" -gt 0 ] || fail "no counts (.gcda) in it"
echo "profile of $counts objects of $src, compiled with $this"
