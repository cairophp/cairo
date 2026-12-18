package phpext

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
)

// CopyFolder copies the folder rel of the app (under base) into dst, which
// is empty, through an os.Root of each: rel cannot leave base, and a link
// or a special file in it is refused, as is a folder past the limits of an
// archive (DefaultLimits). What skip names (a path relative to rel, with
// slashes) is left out, with all under it; skip may be nil.
func CopyFolder(base, rel, dst string, skip func(name string, d fs.DirEntry) bool) error {
	app, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer app.Close()
	from, err := app.OpenRoot(rel)
	if err != nil {
		return fmt.Errorf("the app's folder %s: %w", rel, err)
	}
	defer from.Close()
	to, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer to.Close()
	lim := DefaultLimits
	var count int
	var total int64
	return fs.WalkDir(from.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		if skip != nil && skip(name, d) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if count++; count > lim.Files {
			return fmt.Errorf("the app's folder %s has more than %d entries", rel, lim.Files)
		}
		switch {
		case d.IsDir():
			return to.Mkdir(name, 0o755)
		case !d.Type().IsRegular():
			return fmt.Errorf("the app's folder %s: %s is a link or a special file", rel, name)
		}
		n, err := copyFile(from, to, name, lim.File)
		if total += n; err == nil && total > lim.Bytes {
			err = fmt.Errorf("the app's folder %s has more than %d bytes", rel, lim.Bytes)
		}
		return err
	})
}

func copyFile(from, to *os.Root, name string, max int64) (int64, error) {
	in, err := from.Open(name)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return 0, err
	}
	if !st.Mode().IsRegular() {
		return 0, errors.New(name + " changed while it was copied")
	}
	out, err := to.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, st.Mode().Perm()&0o755|0o644)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, io.LimitReader(in, max+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > max {
		err = fmt.Errorf("%s has more than %d bytes", name, max)
	}
	return n, err
}
