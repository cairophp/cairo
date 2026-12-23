PHP_ARG_ENABLE([clash],
  [whether to enable clash],
  [AS_HELP_STRING([--enable-clash], [Enable clash])],
  [no])

if test "$PHP_CLASH" != "no"; then
  PHP_NEW_EXTENSION(clash, clash.c, $ext_shared,, -DZEND_ENABLE_STATIC_TSRMLS_CACHE=1)
fi
