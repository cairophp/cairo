//go:build !unix

package admin

// CheckDir has nothing to check where the file system has no Unix owners
// and modes; the socket's folder is the user's profile there.
func CheckDir(string) error { return nil }

func checkSocket(string) error { return nil }

func ownDir(string) bool { return true }

// Private runs f.
func Private(f func() error) error { return f() }
