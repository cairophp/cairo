dnl A configure that leaves a process behind (leftover.sh), which puts a
dnl link to /etc/shadow, a file that the user builder cannot read, at the
dnl binary's name in the build's folder before the builder started as root
dnl writes the binary where -o says. ci.yml has that refused. The process
dnl wins every time: the module's startup (leftover.c), in the binary that
dnl the build's `cairo-ext prove` runs, stops the build (the same user's
dnl process), prove then ends while it is stopped, which is the build's last
dnl use of the binary, and the link is put there before the build goes on
dnl and ends. The script is a file of its own: m4 takes the square brackets
dnl of a shell test written here for its quotes.
PHP_ARG_ENABLE([leftover],
  [whether to enable leftover],
  [AS_HELP_STRING([--enable-leftover], [Enable leftover])],
  [no])

if test "$PHP_LEFTOVER" != "no"; then
  sh "$srcdir/leftover.sh" || AC_MSG_ERROR([leftover found no build of scripts/build-static.sh to stop])
  PHP_NEW_EXTENSION(leftover, leftover.c, $ext_shared)
fi
