dnl The builder compiles with no network: this configure fails where it can
dnl reach one, so a build of it that passes had none (ci.yml builds it both
dnl ways).
PHP_ARG_ENABLE([offline],
  [whether to enable offline],
  [AS_HELP_STRING([--enable-offline], [Enable offline])],
  [no])

if test "$PHP_OFFLINE" != "no"; then
  if curl -fsS -m 10 -o /dev/null https://pecl.php.net/ 2>/dev/null; then
    AC_MSG_ERROR([configure reached the network])
  fi
  PHP_NEW_EXTENSION(offline, offline.c, $ext_shared)
fi
