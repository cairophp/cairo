//go:build unix

package admin

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// CheckDir says whether dir is a directory that this user alone may use:
// owned by the user, no access for the group or others, and no link, in a
// directory where nobody else can put another in its place (one of this
// user's or root's, or a sticky one such as /tmp). A socket in any other
// could be another user's.
func CheckDir(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() || !ownedHere(fi) || fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s: not a directory that this user alone may use (0700)", dir)
	}
	parent := filepath.Dir(dir)
	pi, err := os.Stat(parent)
	if err != nil {
		return err
	}
	if !safeParent(pi, os.Getuid()) {
		return fmt.Errorf("%s: in %s, where another user could put a directory of theirs in its place", dir, parent)
	}
	return nil
}

// safeParent says whether only uid or root can rename what is in the
// directory fi: it is theirs, or sticky.
func safeParent(fi os.FileInfo, uid int) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && (int(st.Uid) == uid || st.Uid == 0 || fi.Mode()&os.ModeSticky != 0)
}

// ownDir says whether dir is a directory of this user's, for SocketDir.
func ownDir(dir string) bool {
	fi, err := os.Stat(dir)
	return err == nil && fi.IsDir() && ownedHere(fi)
}

// Private runs f, which makes a file, so that the file is this user's alone
// from the start (umask 0177): a chmod afterwards would follow a link that
// was put in its place meanwhile.
func Private(f func() error) error {
	old := syscall.Umask(0o177)
	defer syscall.Umask(old)
	return f()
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
