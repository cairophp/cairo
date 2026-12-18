package phpext

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"

	"golang.org/x/mod/sumdb/dirhash"
)

// FilesHash is the hash of the files under dir that files names (what
// Unpack returned): go.sum's h1, a SHA-256 of the list of each file's
// SHA-256 and name. It depends on the files alone, not on how an archive
// packed them.
func FilesHash(dir string, files []string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	return dirhash.Hash1(files, func(name string) (io.ReadCloser, error) {
		return root.Open(name)
	})
}

// configs are the files phpize starts from, one of which a source has.
var configs = []string{"config.m4", "config0.m4", "config9.m4"}

// SourceDir is the directory of an unpacked source that phpize runs in,
// relative to root: build-path when the package's composer.json names one,
// else root when it has a config.m4, else the one directory below it that
// has one (a PECL archive keeps package.xml beside name-version/).
func SourceDir(root fs.FS, version string) (string, error) {
	meta, err := ReadMeta(root)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if bp := meta.BuildPath(version); bp != "" {
		bp = path.Clean(bp)
		if !isLocal(bp) || !hasConfig(root, bp) {
			return "", fmt.Errorf("build-path %q has no config.m4", bp)
		}
		return bp, nil
	}
	if hasConfig(root, ".") {
		return ".", nil
	}
	dirs, err := fs.ReadDir(root, ".")
	if err != nil {
		return "", err
	}
	found := ""
	for _, d := range dirs {
		if d.IsDir() && hasConfig(root, d.Name()) {
			if found != "" {
				return "", fmt.Errorf("both %s and %s have a config.m4", found, d.Name())
			}
			found = d.Name()
		}
	}
	if found == "" {
		return "", errors.New("no config.m4 at the top of the source or one level down")
	}
	return found, nil
}

func hasConfig(root fs.FS, dir string) bool {
	for _, c := range configs {
		if st, err := fs.Stat(root, path.Join(dir, c)); err == nil && st.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// ReadMeta reads composer.json at the top of a source: what a PIE package
// says of itself. A source without one gives fs.ErrNotExist.
func ReadMeta(root fs.FS) (Meta, error) {
	var m Meta
	f, err := root.Open("composer.json")
	if err != nil {
		return m, err
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, 1<<20))
	if err := dec.Decode(&m); err != nil {
		return Meta{}, fmt.Errorf("composer.json: %w", err)
	}
	return m, nil
}
