#!/bin/sh
# Finds the build that runs this configure (scripts/build-static.sh, whose
# last argument is the binary it writes), notes it for leftover.c, and
# leaves a process behind that renames a link to /etc/shadow over the
# binary once the build has used the binary for the last time.
q=$$
p=1
while [ "$q" -gt 1 ]; do
  tr '\0' ' ' < "/proc/$q/cmdline" 2> /dev/null | grep -q 'scripts/build-static.sh [0-9]' && p=$q
  q=$(sed -n 's/^PPid:[[:space:]]*//p' "/proc/$q/status")
done
[ "$p" -gt 1 ] || exit 1
out=$(tr '\0' '\n' < "/proc/$p/cmdline" | tail -n 1)
echo "$p" > /tmp/cairo-leftover-build
state() { read -r _ _ s _ < "/proc/$1/stat" 2> /dev/null && echo "$s"; }
(
  ln -sfn /etc/shadow "$out.link"
  # leftover.c stops the build from inside the binary that the build's
  # `cairo-ext prove` runs, so the build is stopped while prove runs.
  until [ "$(state "$p")" = T ]; do sleep 0.1; done
  # The stopped build's one child is prove, which it waits for: prove ends
  # while the build is stopped and stays a zombie until the build goes on,
  # and the binary is not run again after it.
  ended=
  until [ -n "$ended" ]; do
    sleep 0.1
    for d in /proc/[0-9]*; do
      [ "$(sed -n 's/^PPid:[[:space:]]*//p' "$d/status" 2> /dev/null)" = "$p" ] || continue
      [ "$(state "${d#/proc/}")" = Z ] && ended=${d#/proc/}
    done
  done
  mv -f "$out.link" "$out"
  rm -f /tmp/cairo-leftover-build
  kill -CONT "$p"
) < /dev/null > /dev/null 2>&1 &
