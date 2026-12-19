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
// else the one directory nearest the top that has a config.m4, down to two
// levels (a PECL archive keeps package.xml beside name-version/, and a few,
// xhprof's, keep the extension in a folder of that one).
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
	level := []string{"."}
	for depth := 0; depth <= 2 && len(level) > 0; depth++ {
		found, next, err := configsAt(root, level)
		if err != nil {
			return "", err
		}
		switch len(found) {
		case 0:
			level = next
		case 1:
			return found[0], nil
		default:
			return "", fmt.Errorf("both %s and %s have a config.m4", found[0], found[1])
		}
	}
	return "", errors.New("no config.m4 at the top of the source or two levels down")
}

// configsAt returns the directories of level that have a config.m4, and
// the directories one level below them.
func configsAt(root fs.FS, level []string) (found, next []string, err error) {
	for _, dir := range level {
		if hasConfig(root, dir) {
			found = append(found, dir)
		}
		entries, err := fs.ReadDir(root, dir)
		if err != nil {
			return nil, nil, err
		}
		for _, d := range entries {
			if d.IsDir() {
				next = append(next, path.Join(dir, d.Name()))
			}
		}
	}
	return found, next, nil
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
