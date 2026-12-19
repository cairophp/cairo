package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cairophp/cairo/phpext"
)

// sourcesCommand puts the source of each extension of the lock that is not
// PHP's own into DIR/NAME, checked as fetch checks it, with its config.m4 at
// the top: where docker-php-ext-configure and docker-php-ext-install build
// an extension in the Debian image, whose PHP source has PHP's own already.
func sourcesCommand(args []string) error {
	var lock, into string
	var strict bool
	err := flags("sources", args, func(fs *flag.FlagSet) {
		fs.StringVar(&lock, "lock", "", "the app's cairo.lock")
		fs.StringVar(&into, "into", "", "the folder that each source goes into as NAME (/usr/src/php/ext)")
		fs.BoolVar(&strict, "strict", false, "fail on a known vulnerability, or when the advisories cannot be read")
	}, &lock, &into)
	if err != nil {
		return err
	}
	exts, err := readLock(lock)
	if err != nil {
		return err
	}
	f := fetcher{client: phpext.Client(), lockDir: filepath.Dir(lock)}
	if f.phpVersion, f.php, err = phpVersion(); err != nil {
		return err
	}
	// The sources are fetched beside where they go, so each is moved there.
	if f.out, err = os.MkdirTemp(into, ".cairo-ext-"); err != nil {
		return err
	}
	defer os.RemoveAll(f.out)
	var cancel context.CancelFunc
	f.ctx, cancel = context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	for _, e := range exts {
		if e.Kind() == phpext.PHP {
			continue
		}
		if err := f.place(e, into); err != nil {
			return fmt.Errorf("extension %s: %w", e.Name, err)
		}
		fmt.Fprintf(os.Stderr, "cairo-ext: %s: %s, checked\n", e.Name, describe(e))
	}
	return advise(f.ctx, exts, strict)
}

// place fetches e's source and moves the folder of its config.m4 to
// into/NAME, which must not be there: PHP's own of that name is.
func (f fetcher) place(e phpext.Extension, into string) error {
	dst := filepath.Join(into, strings.ToLower(e.Name))
	if _, err := os.Lstat(dst); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s is there already: PHP has an extension of that name", dst)
	}
	if err := f.fetch(e); err != nil {
		return err
	}
	root := filepath.Join(f.out, strings.ToLower(e.Name))
	rel, err := phpext.SourceDir(os.DirFS(root), versionOf(e, f.phpVersion))
	if err != nil {
		return err
	}
	dir := filepath.Join(root, filepath.FromSlash(rel))
	if err := checkOptions(e, root, dir); err != nil {
		return err
	}
	return os.Rename(dir, dst)
}
