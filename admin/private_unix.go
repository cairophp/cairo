//go:build unix

package admin

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// CheckDir says whether dir is a directory that this user alone may use:
// owned by the user, no access for the group or others, and no link. A
// socket in any other could be another user's.
func CheckDir(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() || !ownedHere(fi) || fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s: not a directory that this user alone may use (0700)", dir)
	}
	return nil
}

// checkSocket says whether path is a socket of this user's in such a
// directory.
func checkSocket(path string) error {
	if err := CheckDir(filepath.Dir(path)); err != nil {
		return err
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSocket == 0 || !ownedHere(fi) {
		return fmt.Errorf("%s: not a socket of this user's", path)
	}
	return nil
}

func ownedHere(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}
