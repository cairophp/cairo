# The static binary for glibc, which loads extensions: Cairo, PHP and their C
# libraries linked in, glibc itself shared, PHP's symbols exported:
#   docker build -f Dockerfile.gnu --output dist .
# writes dist/cairo and dist/cairo-dev.tar.gz, the headers, php-config and
# phpize of its PHP for building extensions (see scripts/build-static.sh).
# Built on Debian 12, so it runs where glibc is 2.36 or newer.
FROM golang:1.27-trixie AS go

FROM debian:bookworm AS source
RUN apt-get update && apt-get install -y --no-install-recommends \
      build-essential autoconf bison flex re2c pkg-config cmake curl ca-certificates xz-utils perl patch file \
      libssl-dev zlib1g-dev libbz2-dev liblzma-dev libxml2-dev libsqlite3-dev libicu-dev \
      libsodium-dev libgmp-dev libpng-dev libjpeg-dev libwebp-dev libfreetype-dev libbrotli-dev \
    && rm -rf /var/lib/apt/lists/*
COPY --from=go /usr/local/go /usr/local/go
ENV PATH=/usr/local/go/bin:$PATH
WORKDIR /src
# The libraries and PHP, cached apart from Cairo's code as in Dockerfile.static.
ARG PHP_VERSION=8.6.0
ENV WORK=/work
COPY scripts/build-static.sh scripts/
RUN STAGE=libs scripts/build-static.sh "$PHP_VERSION"
COPY scripts/php-sha256 scripts/
COPY scripts/php-patches scripts/php-patches
RUN STAGE=php scripts/build-static.sh "$PHP_VERSION"
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG CAIRO_VERSION=dev
# What the stages below build, and what the builder says of itself.
ENV CAIRO_PHP_VERSION=$PHP_VERSION CAIRO_VERSION=$CAIRO_VERSION

FROM source AS build
ARG CAIRO_TAGS=deprecated_topic,deprecated_claim
RUN --mount=type=cache,target=/root/.cache/go-build scripts/build-static.sh "$CAIRO_PHP_VERSION" /out/cairo

# The builder, ghcr.io/cairophp/cairo-builder:0.18-php8.6-gnu: this build's
# libraries, PHP and source, for a binary with an app's Go modules in it
# (scripts/cairo-build, its entry point). One build here leaves Go's caches
# of Cairo's packages and of govulncheck in the image, so a build of an
# app's is a compile of what it adds and a link. Not a stage of the binary:
#   docker build -f Dockerfile.gnu --target builder -t cairo-builder .
FROM source AS builder
RUN scripts/cairo-build -o /tmp/cairo && rm -f /tmp/cairo /tmp/cairo-dev.tar.gz
ENTRYPOINT ["/src/scripts/cairo-build"]

# The builder with Rust, ghcr.io/cairophp/cairo-builder:0.18-php8.6-gnu-rust: the
# builder and Rust's own release for this machine (scripts/install-rust.sh),
# for an app's library in Rust (cairo-build --with-rust). The build of the
# example's library shows that one links here, and leaves the crates that
# an app's library shares with it in cargo's cache:
#   docker build -f Dockerfile.gnu --target builder-rust -t cairo-builder-rust .
FROM builder AS builder-rust
RUN scripts/install-rust.sh
RUN scripts/cairo-build --with-rust /src/examples/native-rust -o /tmp/cairo \
    && /tmp/cairo funcs | grep -q monitor.uptime \
    && rm -f /tmp/cairo /tmp/cairo-dev.tar.gz

FROM scratch
COPY --from=build /out/cairo /out/cairo-dev.tar.gz /
