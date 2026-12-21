dnl A configure that leaves a process behind (leftover.sh): once the build
dnl that ran it ends, the process puts a link to /etc/shadow, which the user
dnl builder cannot read, at the binary's name in the build's folder, before
dnl the builder started as root writes the binary where -o says. ci.yml has
dnl it refused. The script is a file of its own: m4 takes the square
dnl brackets of a shell test written here for its quotes.
PHP_ARG_ENABLE([leftover],
  [whether to enable leftover],
  [AS_HELP_STRING([--enable-leftover], [Enable leftover])],
  [no])

if test "$PHP_LEFTOVER" != "no"; then
  sh "$srcdir/leftover.sh"
  PHP_NEW_EXTENSION(leftover, leftover.c, $ext_shared)
fi
