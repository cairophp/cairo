//go:build unix

package admin

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

type dirInfo struct {
	mode fs.FileMode
	uid  uint32
}

func (d dirInfo) Name() string       { return "d" }
func (d dirInfo) Size() int64        { return 0 }
func (d dirInfo) Mode() fs.FileMode  { return d.mode | fs.ModeDir }
func (d dirInfo) ModTime() time.Time { return time.Time{} }
func (d dirInfo) IsDir() bool        { return true }
func (d dirInfo) Sys() any           { return &syscall.Stat_t{Uid: d.uid} }

// The socket's directory is in a directory where only its user or root can
// rename it: theirs, root's, or a sticky one. Another user's is refused.
func TestTheSocketsDirectoryIsInASafeOne(t *testing.T) {
	for _, tc := range []struct {
		name string
		info dirInfo
		safe bool
	}{
		{"the user's", dirInfo{0o700, 1000}, true},
		{"root's", dirInfo{0o755, 0}, true},
		{"sticky (/tmp)", dirInfo{0o777 | fs.ModeSticky, 0}, true},
		{"another user's, sticky", dirInfo{0o777 | fs.ModeSticky, 2000}, true},
		{"another user's", dirInfo{0o700, 2000}, false},
		{"another user's, open to all", dirInfo{0o777, 2000}, false},
	} {
		if got := safeParent(tc.info, 1000); got != tc.safe {
			t.Errorf("%s: safe %v, want %v", tc.name, got, tc.safe)
		}
	}
}

// An XDG_RUNTIME_DIR that is not the user's (root under sudo -E) is not
// where the sockets go.
func TestSocketDirIsInTheUsersOwnRuntimeDir(t *testing.T) {
	own := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", own)
	if got := SocketDir(); got != filepath.Join(own, "cairo") {
		t.Errorf("the user's own: %s", got)
	}
	if os.Getuid() == 0 {
		t.Skip("root owns /")
	}
	t.Setenv("XDG_RUNTIME_DIR", "/")
	if got, want := SocketDir(), filepath.Join(os.TempDir(), "cairo-"+strconv.Itoa(os.Getuid())); got != want {
		t.Errorf("another user's runtime directory: %s, want %s", got, want)
	}
}
