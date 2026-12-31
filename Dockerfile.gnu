# The static binary for glibc, which loads extensions: Cairo, PHP and their C
# libraries linked in, glibc itself shared, PHP's symbols exported:
#   docker build -f Dockerfile.gnu --output dist .
# writes dist/cairo and dist/cairo-dev.tar.gz, the headers, php-config and
# phpize of its PHP for building extensions (see scripts/build-static.sh).
# Built on Debian 13: the newest glibc symbol it takes is 2.38's (CI's
# "Inspect it" prints it), so it runs where glibc is that or newer.

# The profile that PHP is compiled with, as in Dockerfile.static: an image of
# the counts of a training run (the stage pgo-counts below), which a release
# takes by the digest that scripts/pgo-profiles pins. scratch is none.
ARG PGO_PROFILE=scratch
FROM ${PGO_PROFILE} AS pgo-profile

FROM golang:1.27-trixie AS go

# libzstd-dev is for Debian 13's OpenSSL, whose static libraries need zstd
# (certificate compression): without it no link test of PHP's configure
# passes after OpenSSL's.
FROM debian:trixie AS tools
RUN apt-get update && apt-get install -y --no-install-recommends \
      build-essential autoconf bison flex re2c pkg-config cmake curl ca-certificates xz-utils perl patch file \
      libssl-dev libzstd-dev zlib1g-dev libbz2-dev liblzma-dev libxml2-dev libsqlite3-dev libicu-dev \
      libsodium-dev libgmp-dev libpng-dev libjpeg-dev libwebp-dev libfreetype-dev libbrotli-dev \
    && rm -rf /var/lib/apt/lists/*
COPY --from=go /usr/local/go /usr/local/go
ENV PATH=/usr/local/go/bin:$PATH
# The user that an app's build runs as in the builder image (below).
RUN useradd --create-home --uid 10001 builder
WORKDIR /src

FROM tools AS source
# The libraries and PHP, cached apart from Cairo's code as in Dockerfile.static.
ARG PHP_VERSION=8.6.1
ENV WORK=/work
COPY scripts/build-static.sh scripts/
RUN STAGE=libs scripts/build-static.sh "$PHP_VERSION"
COPY scripts/php-sha256 scripts/pgo-check.sh scripts/patch-php.sh scripts/
COPY scripts/php-patches scripts/php-patches
# PHP, compiled with the profile where the build names one. It is mounted
# for this step alone and cannot be written, so no image keeps it.
# PHP_PGO=generate is the other build of a profile: a PHP that counts what
# it runs, for the stage pgo-train below and for no binary to serve with.
ARG PGO_PROFILE
ARG PHP_PGO=""
RUN --mount=type=bind,from=pgo-profile,target=/pgo-profile \
    if [ "$PGO_PROFILE" != scratch ]; then export PHP_PGO_PROFILE=/pgo-profile PHP_PGO_NAME="$PGO_PROFILE"; fi; \
    STAGE=php scripts/build-static.sh "$PHP_VERSION"
COPY go.mod go.sum ./
# Go's modules are the builder's user's, who may add an app's.
ENV GOPATH=/go
RUN mkdir -p /go && chown builder /go
USER builder
RUN go mod download
USER root
COPY --chown=builder . .
ARG CAIRO_VERSION=dev
# What the stages below build, and what the builder says of itself.
ENV CAIRO_PHP_VERSION=$PHP_VERSION CAIRO_VERSION=$CAIRO_VERSION

FROM source AS build
RUN --mount=type=cache,target=/root/.cache/go-build scripts/build-static.sh "$CAIRO_PHP_VERSION" /out/cairo

# The builder, ghcr.io/cairophp/cairo-builder:0.19-php8.6-gnu: this build's
# libraries, PHP and source, for a binary with an app's Go modules and PHP
# extensions in it (scripts/cairo-build, its entry point, also on PATH as
# cairo-build). One build here leaves Go's caches
# of Cairo's packages and of govulncheck in the image, so a build of an
# app's is a compile of what it adds and a link. Not a stage of the binary:
#   docker build -f Dockerfile.gnu --target builder -t cairo-builder .
FROM source AS builder
# An app's build runs as the user builder (the cairo CLI's): it writes what
# a build makes, Go's build cache, WORK's outputs and the headers that one
# extension installs for the next (PHP's include/php/ext), and cannot change
# the libraries and PHP above, or put others in their place: WORK stays
# root's, with the sticky bit, so the user makes its own files there and
# moves none of root's (CI tries). The image's user stays root, which older
# CLIs run it as. cairo-ext builds the extensions (scripts/build-static.sh).
RUN CGO_ENABLED=0 GOCACHE=/tmp/go-ext go build -trimpath -o /usr/local/bin/cairo-ext ./scripts/cairo-ext \
    && rm -rf /tmp/go-ext \
    && ln -s /src/scripts/cairo-build /usr/local/bin/cairo-build \
    && mkdir /var/cache/go-build \
    && chown builder /src /var/cache/go-build "/opt/cairo/php${CAIRO_PHP_VERSION%.*}/include/php/ext" \
    && chmod 1777 /work
ENV GOCACHE=/var/cache/go-build
USER builder
RUN scripts/cairo-build -o /tmp/cairo && rm -f /tmp/cairo /tmp/cairo-dev.tar.gz
USER root
# What the cairo CLI may ask of this builder: 2 is a build in two steps
# (cairo-build fetch, then the build with no network, as the user builder)
# and --extensions. A builder with no label is run whole, as root.
LABEL io.cairophp.cairo-build="2"
ENTRYPOINT ["/src/scripts/cairo-build"]

# Rust's own release for this machine, and cargo-audit. They take nothing of
# Cairo's, so no change of its code builds them again. cargo-audit is a few
# hundred crates to compile and a stage with the one program in it, so CI
# keeps it from run to run for a few megabytes.
FROM tools AS rust
COPY scripts/install-rust.sh scripts/
RUN scripts/install-rust.sh /opt/rust
ENV PATH=/opt/rust/bin:$PATH

FROM rust AS cargo-audit-build
COPY scripts/install-cargo-audit.sh scripts/
RUN scripts/install-cargo-audit.sh /opt/cargo-audit

FROM scratch AS cargo-audit
COPY --from=cargo-audit-build /opt/cargo-audit/bin/cargo-audit /bin/

# The builder with Rust, ghcr.io/cairophp/cairo-builder:0.19-php8.6-gnu-rust: the
# builder, Rust and cargo-audit, for an app's library in Rust (cairo-build
# --with-rust). The build of the example's library shows that one links here,
# and leaves the crates that an app's library shares with it in cargo's cache:
#   docker build -f Dockerfile.gnu --target builder-rust -t cairo-builder-rust .
FROM builder AS builder-rust
COPY --from=rust /opt/rust/ /usr/local/
COPY --from=cargo-audit /bin/ /usr/local/bin/
RUN mkdir /var/cache/cargo && chown builder /var/cache/cargo
ENV CARGO_HOME=/var/cache/cargo
USER builder
RUN scripts/cairo-build --with-rust /src/examples/native-rust -o /tmp/cairo \
    && /tmp/cairo funcs | grep -q monitor.uptime \
    && rm -f /tmp/cairo /tmp/cairo-dev.tar.gz
USER root

# The first build of a profile: a binary whose PHP counts what it runs, the
# training run with it (scripts/pgo-train: the pages of this repository's
# own training app and classic example) and, as an image of their own, the
# counts it left, which is what PGO_PROFILE above takes:
#   docker build -f Dockerfile.gnu --build-arg PHP_PGO=generate --target pgo-counts -t cairo-pgo .
# .github/workflows/pgo-profile.yml makes a release's. The training has no
# network: what shapes the profile is in this build before it starts.
FROM source AS pgo-train
ARG PHP_PGO=""
RUN --mount=type=cache,target=/root/.cache/go-build \
    if [ "$PHP_PGO" != generate ]; then echo "the stage pgo-train needs --build-arg PHP_PGO=generate" >&2; exit 1; fi; \
    scripts/build-static.sh "$CAIRO_PHP_VERSION" /tmp/cairo \
    && CGO_ENABLED=0 go build -o /tmp/pgo-train ./scripts/pgo-train
RUN --network=none /tmp/pgo-train /tmp/cairo && ls "$WORK"/pgo/*.gcda > /dev/null

FROM scratch AS pgo-counts
COPY --from=pgo-train /work/pgo/ /

FROM scratch
COPY --from=build /out/cairo /out/cairo-dev.tar.gz /
