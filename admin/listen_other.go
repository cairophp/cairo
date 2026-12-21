//go:build !linux

package admin

import "net"

// ListenPrivate listens on the Unix socket path, made this user's alone
// from the start (Private).
func ListenPrivate(path string) (net.Listener, error) {
	var ln net.Listener
	err := Private(func() (err error) {
		ln, err = net.Listen("unix", path)
		return err
	})
	return ln, err
}
