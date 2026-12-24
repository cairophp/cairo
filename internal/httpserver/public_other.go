//go:build !linux

package httpserver

// lacks is the short way of public_linux.go, which no other system has:
// every name goes the whole way through the os.Root.
func (c *confined) lacks(string) bool { return false }
