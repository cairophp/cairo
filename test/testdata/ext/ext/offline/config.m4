dnl The builder compiles with no network: this configure fails where the
dnl build has a route out (a default route, IPv4 or IPv6, on a device other
dnl than lo), so a build of it that passes had none (ci.yml builds it both
dnl ways). A route and not an answer from a host: no host answers every time.
PHP_ARG_ENABLE([offline],
  [whether to enable offline],
  [AS_HELP_STRING([--enable-offline], [Enable offline])],
  [no])

if test "$PHP_OFFLINE" != "no"; then
  if awk '$1 != "Iface" && $2 == "00000000" { r = 1 } END { exit !r }' /proc/net/route 2>/dev/null ||
    awk '$1 == "00000000000000000000000000000000" && $2 == "00" && $10 != "lo" { r = 1 } END { exit !r }' /proc/net/ipv6_route 2>/dev/null; then
    AC_MSG_ERROR([configure has a route to a network])
  fi
  PHP_NEW_EXTENSION(offline, offline.c, $ext_shared)
fi
