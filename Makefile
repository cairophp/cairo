PHP_PREFIX ?= /opt/php-zts
# The newest PHP of .github/php-versions.json.
PHP_VERSION ?= 8.6.1
PHP_CONFIG ?= $(PHP_PREFIX)/bin/php-config
VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

# Go build tags: `make build TAGS=rust` links a library of native functions
# written in Rust (cmd/cairo/rust.go).
TAGS ?=

export CGO_ENABLED = 1
# Go's build cache does not see PHP's headers change: the version in the
# flags keeps it from linking code compiled against another PHP.
# PHP is a library of its own here, so the binary reads the thread's PHP
# globals through a pointer of its own, as a loaded extension does
# (internal/core/tsrm_cache.c).
export CGO_CFLAGS  = $(shell $(PHP_CONFIG) --includes) -DCAIRO_PHP_VERNUM=$(shell $(PHP_CONFIG) --vernum) -DZEND_ENABLE_STATIC_TSRMLS_CACHE=1 -DZEND_COMPILE_DL_EXT=1
# The binary's own PQexecParams(), PQfinish() and PQreset()
# (internal/sapi/pgsql_kept.c) are for pdo_pgsql's calls. The linker lists a
# symbol of the executable for other libraries only when one that it links
# with asks for it, and a pdo_pgsql that PHP loads as an extension comes
# later, so these are listed in any case. Here and not in a #cgo line, which
# may not name the flag.
KEPT_EXPORTS = -Wl,--export-dynamic-symbol=PQexecParams -Wl,--export-dynamic-symbol=PQfinish -Wl,--export-dynamic-symbol=PQreset
export CGO_LDFLAGS = -L$(PHP_PREFIX)/lib -Wl,-rpath,$(PHP_PREFIX)/lib $(KEPT_EXPORTS)

.PHONY: build test vuln run php static stubs

build:
	go build -tags "$(TAGS)" -ldflags "-X main.version=$(VERSION)" -o bin/cairo ./cmd/cairo

# The end-to-end tests run one after another and take about ten minutes on a
# CI machine, which is where Go ends a test binary by default.
test:
	go vet -tags "$(TAGS)" ./...
	go test -tags "$(TAGS)" ./... -count=1 -timeout 20m -v

# The Go modules with a known vulnerability (vuln.go.dev) that Cairo's code
# reaches. CI runs it; a finding there means a module needs its fixed version.
# The tool is built with this module's Go, not the older one its own go.mod
# asks for: it reads the standard library of the Go it was built with.
vuln:
	GOTOOLCHAIN=$(shell go env GOVERSION) go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 -tags "$(TAGS)" ./...

run: build
	./bin/cairo serve examples/greeter/server.php

# Build PHP (ZTS + embed, opcache and the extensions in scripts/build-php.sh) into $(PHP_PREFIX).
# Needs a C toolchain, bison, re2c and the -dev packages listed in that script.
php:
	scripts/build-php.sh $(PHP_VERSION) $(PHP_PREFIX)

# One static binary (musl, PHP and its extensions linked in) in dist/cairo. Needs Docker.
static:
	docker build -f Dockerfile.static --build-arg CAIRO_VERSION=$(VERSION) --output dist .

# Regenerate stubs/cairo.php (Cairo's PHP API for IDEs) from the PHP files of the core and the extensions.
stubs:
	php scripts/stubs.php > stubs/cairo.php
	php scripts/php-calls.php > internal/sapi/php_calls.txt
