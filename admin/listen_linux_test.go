//go:build linux

package admin

import (
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// The socket is 0600 as it is made, under a umask that would make it 0755,
// and the umask stays as it was: other threads make files meanwhile. The
// socket answers, and goes with the listener.
func TestListenPrivateLeavesTheUmask(t *testing.T) {
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)
	path := filepath.Join(t.TempDir(), "a.sock")
	ln, err := ListenPrivate(path)
	if err != nil {
		t.Fatal(err)
	}
	if now := syscall.Umask(0o022); now != 0o022 {
		t.Errorf("the umask is %#o after the listen, want 0o22", now)
	}
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm() != 0o600 {
		t.Errorf("the socket is %v, want a socket at 0600", fi.Mode())
	}
	go func() {
		if c, err := ln.Accept(); err == nil {
			c.Close()
		}
	}()
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	ln.Close()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("the socket is still there after the listener closed: %v", err)
	}
}
