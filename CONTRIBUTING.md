# Contributing to Cairo

Thank you for looking. You don't need to know Go or C to help.

## Ways to help

- **Run your app on Cairo and tell us what happened.** This helps most, also
  when it simply works. The
  [compatibility page](https://github.com/cairophp/docs/blob/main/compatibility.md)
  lists what was tried and what nobody has run yet. Open an
  [app report](https://github.com/cairophp/cairo/issues/new?template=app_report.yml).
- **Report a bug** with the smallest `server.php` that shows it, in a
  [bug report](https://github.com/cairophp/cairo/issues/new?template=bug_report.yml).
- **Improve the documentation**, which is in
  [cairophp/docs](https://github.com/cairophp/docs).
- **Pick an issue** labelled
  [good first issue](https://github.com/cairophp/cairo/labels/good%20first%20issue)
  or [help wanted](https://github.com/cairophp/cairo/labels/help%20wanted).

Security problems are reported in private: see [SECURITY.md](SECURITY.md).

## Before you write code

For a fix, open the pull request. For a new feature or a change of the API,
open an issue first, so that you don't spend a weekend on something that
would not be merged.

[AGENTS.md](AGENTS.md) has the map of the code, how to build it, and the
rules a change follows. Coding agents read it, and it is the best page for
people too.

## Build and test

With Docker and Go, and no PHP on your machine:

```sh
make static     # dist/cairo; about 17 minutes the first time, seconds after that
CAIRO_TEST_BIN=$PWD/dist/cairo CAIRO_TEST_STATIC=1 go test ./test -count=1 -timeout 20m
```

The database tests skip themselves when no database is named;
[Building and testing](AGENTS.md#building-and-testing) says how to start one,
and how to build with a PHP of your own instead.

## Pull requests

- Branch from `main` and keep one concern to a pull request.
- Add a test. For something that waits, show that only its fiber waits.
- Add a line under Unreleased in [CHANGELOG.md](CHANGELOG.md).
- Say what you ran and which tests skipped.
- Tools that write code are fine. Say that you used one, and read every line
  before you send it: you answer for it in the review.

By contributing you agree that your work is licensed under
[Apache-2.0](LICENSE), as Cairo is, and that you follow the
[code of conduct](CODE_OF_CONDUCT.md).
