// Command cairo-ext compiles the PHP extensions that an app's cairo.lock
// pins into a static Cairo binary. scripts/cairo-build runs it in the
// builder image, in three steps that a build keeps apart:
//
//	go run ./scripts/cairo-ext fetch -lock /ext/cairo.lock -out /work/ext/src
//	go run ./scripts/cairo-ext build -lock /ext/cairo.lock -src /work/ext/src -work /work/ext/build
//	go run ./scripts/cairo-ext prove -lock /ext/cairo.lock -bin /out/cairo
//
// fetch is the one step with the network: it downloads each source, checks
// it against its pin and unpacks it, with Cairo's own code alone (package
// phpext), and asks Packagist for advisories. build compiles each source as
// PHP compiles its built-in extensions (phpize, configure with the options
// the extension declares, make), checks that no extension defines what the
// rest of the binary defines, and writes the object that lists their module
// entries and the flags that link them, for scripts/build-static.sh. prove
// runs the binary: php -m lists the release's modules and exactly the added
// ones, php --ri answers for each, and a server answers on several threads.
//
// The Debian image has it for sources alone, which fetches and checks the
// sources as fetch does and leaves each where docker-php-ext-install builds
// one, for the image's PHP to build and load:
//
//	cairo-ext sources -lock /ext/cairo.lock -into /usr/src/php/ext
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/cairophp/cairo/phpext"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "fetch":
		err = fetchCommand(os.Args[2:])
	case "build":
		err = buildCommand(os.Args[2:])
	case "prove":
		err = proveCommand(os.Args[2:])
	case "sources":
		err = sourcesCommand(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "cairo-ext:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: cairo-ext fetch|build|prove|sources -lock cairo.lock ...")
	os.Exit(2)
}

// flags reads a command's flags and refuses one that is missing.
func flags(name string, args []string, define func(*flag.FlagSet), need ...*string) error {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	define(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%s: unexpected %q", name, fs.Arg(0))
	}
	for _, p := range need {
		if *p == "" {
			return fmt.Errorf("%s: a flag is missing (%s -h)", name, name)
		}
	}
	return nil
}

// lockFile is what the builder reads of cairo.lock: its extensions.
type lockFile struct {
	Extensions []phpext.Extension `json:"extensions"`
}

// readLock reads and checks the extensions of the lock at file.
func readLock(file string) ([]phpext.Extension, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var lock lockFile
	if err := json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&lock); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if len(lock.Extensions) == 0 {
		return nil, fmt.Errorf("%s pins no extension", file)
	}
	if err := phpext.CheckAll(lock.Extensions); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return lock.Extensions, nil
}

// phpVersion is the builder's PHP, which the image names.
func phpVersion() (string, phpext.Version, error) {
	s := os.Getenv("CAIRO_PHP_VERSION")
	if s == "" {
		return "", phpext.Version{}, errors.New("CAIRO_PHP_VERSION names no PHP: run in the builder image, or set it")
	}
	v, err := phpext.ParseVersion(s)
	return s, v, err
}
