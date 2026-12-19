package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/cairophp/cairo/phpext"
)

// The files that scripts/build-static.sh reads from the folder link, each
// one line: the flags that link the extensions in, the libraries they need
// (inside the group of the binary's own), and what `cairo version` says of
// them (main.extensions).
const (
	linkObjects    = "objects"
	linkLibraries  = "libraries"
	linkProvenance = "provenance"
)

// safeWordRE is what a word of those files may hold: each goes into a
// command line that Go's linker splits at spaces.
var safeWordRE = regexp.MustCompile(`^[A-Za-z0-9_.,:;|/+=@-]+$`)

// writeLink writes the object that lists the module entries of the
// extensions (cairo_extra_modules, which internal/core/extra_modules.c
// registers with PHP's own), and the flags that link it with their
// archives, whole: a symbol of an extension's that another definition
// shares then fails the link, which checkSymbols has said first.
func writeLink(c compiler, done []compiled) error {
	dir := filepath.Join(c.work, "link")
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	list := filepath.Join(dir, "cairo_extra_modules.c")
	if err := os.WriteFile(list, []byte(moduleList(done)), 0o644); err != nil {
		return err
	}
	obj := filepath.Join(dir, "cairo_extra_modules.o")
	if err := run(dir, nil, c.cc, "-O2", "-fPIC", "-c", list, "-o", obj); err != nil {
		return err
	}
	objects := []string{obj, "-Wl,--whole-archive"}
	var libraries []string
	seen := map[string]bool{}
	for _, one := range done {
		objects = append(objects, one.archive)
		for _, l := range one.libs {
			if !seen[l] {
				seen[l] = true
				libraries = append(libraries, l)
			}
		}
	}
	objects = append(objects, "-Wl,--no-whole-archive")
	prov := provenance(c, done)
	for name, words := range map[string][]string{linkObjects: objects, linkLibraries: libraries, linkProvenance: {prov}} {
		for _, w := range words {
			if !safeWordRE.MatchString(w) {
				return fmt.Errorf("%q cannot go on the linker's command line", w)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Join(words, " ")+"\n"), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// moduleList is the C of the list. A module entry is only pointed at, so
// the struct needs no definition and the file no header of PHP's.
func moduleList(done []compiled) string {
	var b strings.Builder
	b.WriteString("/* The PHP extensions that scripts/cairo-ext built into this binary. */\n")
	b.WriteString("typedef struct _zend_module_entry zend_module_entry;\n")
	for _, one := range done {
		fmt.Fprintf(&b, "extern zend_module_entry %s;\n", one.entry)
	}
	b.WriteString("zend_module_entry *const cairo_extra_modules[] = {\n")
	for _, one := range done {
		fmt.Fprintf(&b, "\t&%s,\n", one.entry)
	}
	b.WriteString("\t0,\n};\n")
	return b.String()
}

// provenance is what the binary says of each extension: its name, where
// its source came from and what pins it, and its options; an app's folder
// is pinned by the hash of the files it was built from.
func provenance(c compiler, done []compiled) string {
	entries := make([]string, 0, len(done))
	for _, one := range done {
		e := one.ext
		fields := []string{e.Name, string(e.Kind())}
		switch e.Kind() {
		case phpext.PHP:
			fields = append(fields, "php-"+c.phpVersion)
		case phpext.PECL:
			fields = append(fields, e.PECL, "sha256:"+e.SHA256)
		case phpext.PIE:
			fields = append(fields, e.PIE, e.Version, "commit:"+e.Commit, "files:"+e.Files)
		case phpext.Path:
			fields = append(fields, e.Path, "files:"+one.files)
		}
		if len(e.Options) > 0 {
			fields = append(fields, "options:"+strings.Join(e.Options, ";"))
		}
		entries = append(entries, strings.Join(fields, "|"))
	}
	return strings.Join(entries, ",")
}

// folderHash is the hash of the files of a folder, by the rule of a PIE
// source's.
func folderHash(dir string) (string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		files = append(files, filepath.ToSlash(rel))
		return err
	})
	if err != nil {
		return "", err
	}
	return phpext.FilesHash(dir, files)
}
