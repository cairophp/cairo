# Builds Cairo against a ZTS PHP with the embed SAPI, then ships a slim image.
FROM golang:1.27-trixie AS build
RUN apt-get update && apt-get install -y --no-install-recommends \
      build-essential autoconf bison re2c pkg-config xz-utils curl ca-certificates \
      libxml2-dev libsqlite3-dev libcurl4-openssl-dev libssl-dev libonig-dev libicu-dev libsodium-dev libzip-dev zlib1g-dev libbz2-dev libgmp-dev libpng-dev libjpeg-dev libwebp-dev libfreetype-dev libpq-dev \
    && rm -rf /var/lib/apt/lists/*
# What build-php.sh reads, laid out as in the repository: the check of the
# copied layouts (scripts/check-layouts.sh) finds its files from the root.
COPY scripts/build-php.sh scripts/patch-php.sh scripts/check-layouts.sh scripts/php-sha256 /php-build/scripts/
COPY scripts/php-patches /php-build/scripts/php-patches
COPY scripts/php-layouts /php-build/scripts/php-layouts
COPY internal/sapi/copied_layouts.h /php-build/internal/sapi/
RUN /php-build/scripts/build-php.sh 8.6.1 /opt/php-zts
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN make build

FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates \
      libxml2 libsqlite3-0 libcurl4t64 libssl3t64 libonig5 libicu76 libsodium23 libzip5 zlib1g libbz2-1.0 libgmp10 \
      libpng16-16t64 libjpeg62-turbo libwebp7 libwebpdemux2 libwebpmux3 libfreetype6 libpq5 \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build /opt/php-zts/lib/libphp.so /opt/php-zts/lib/libphp.so
COPY --from=build /src/bin/cairo /usr/local/bin/cairo
COPY examples /app/examples
WORKDIR /app
EXPOSE 8080 9000
ENTRYPOINT ["cairo", "run"]
CMD ["examples/greeter/server.php"]
