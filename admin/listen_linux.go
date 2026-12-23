//go:build linux

package admin

import (
	"net"
	"os"
	"syscall"
)

// ListenPrivate listens on the Unix socket path, made this user's alone
// (0600) from the start: Linux gives the file it binds the mode of the
// socket, which is set before, so the process's umask, which every thread
// shares, is left as it is. A chmod afterwards would follow a link that was
// put in its place meanwhile.
func ListenPrivate(path string) (net.Listener, error) {
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, os.NewSyscallError("socket", err)
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close() // the listener has its own copy
	if err := syscall.Fchmod(fd, 0o600); err != nil {
		return nil, os.NewSyscallError("fchmod", err)
	}
	if err := syscall.Bind(fd, &syscall.SockaddrUnix{Name: path}); err != nil {
		return nil, &net.OpError{Op: "listen", Net: "unix", Addr: &net.UnixAddr{Name: path, Net: "unix"}, Err: os.NewSyscallError("bind", err)}
	}
	if err := syscall.Listen(fd, syscall.SOMAXCONN); err != nil {
		os.Remove(path)
		return nil, os.NewSyscallError("listen", err)
	}
	ln, err := net.FileListener(f)
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(true) // as net.Listen's does
	return ln, nil
}
