# The static binary for glibc, which loads extensions: Cairo, PHP and their C
# libraries linked in, glibc itself shared, PHP's symbols exported:
#   docker build -f Dockerfile.gnu --output dist .
# writes dist/cairo and dist/cairo-dev.tar.gz, the headers, php-config and
# phpize of its PHP for building extensions (see scripts/build-static.sh).
# Built on Debian 13: the newest glibc symbol it takes is 2.38's (CI's
# "Inspect it" prints it), so it runs where glibc is that or newer.
FROM golang:1.27-trixie AS go

# libzstd-dev is for Debian 13's OpenSSL, whose static libraries need zstd
# (certificate compression): without it no link test of PHP's configure
# passes after OpenSSL's.
FROM debian:trixie AS source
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
# The libraries and PHP, cached apart from Cairo's code as in Dockerfile.static.
ARG PHP_VERSION=8.6.1
ENV WORK=/work
COPY scripts/build-static.sh scripts/
RUN STAGE=libs scripts/build-static.sh "$PHP_VERSION"
COPY scripts/php-sha256 scripts/
COPY scripts/php-patches scripts/php-patches
RUN STAGE=php scripts/build-static.sh "$PHP_VERSION"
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
ARG CAIRO_TAGS=deprecated_topic,deprecated_claim
RUN --mount=type=cache,target=/root/.cache/go-build scripts/build-static.sh "$CAIRO_PHP_VERSION" /out/cairo

# The builder, ghcr.io/cairophp/cairo-builder:0.18-php8.6-gnu: this build's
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

# The builder with Rust, ghcr.io/cairophp/cairo-builder:0.18-php8.6-gnu-rust: the
# builder and Rust's own release for this machine (scripts/install-rust.sh),
# for an app's library in Rust (cairo-build --with-rust). The build of the
# example's library shows that one links here, and leaves the crates that
# an app's library shares with it in cargo's cache:
#   docker build -f Dockerfile.gnu --target builder-rust -t cairo-builder-rust .
FROM builder AS builder-rust
RUN scripts/install-rust.sh && mkdir /var/cache/cargo && chown builder /var/cache/cargo
ENV CARGO_HOME=/var/cache/cargo
USER builder
RUN scripts/cairo-build --with-rust /src/examples/native-rust -o /tmp/cairo \
    && /tmp/cairo funcs | grep -q monitor.uptime \
    && rm -f /tmp/cairo /tmp/cairo-dev.tar.gz
USER root

FROM scratch
COPY --from=build /out/cairo /out/cairo-dev.tar.gz /
