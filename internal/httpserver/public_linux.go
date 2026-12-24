package httpserver

import "golang.org/x/sys/unix"

// lacks reports whether the directory has no entry named first, the first
// part of a path, which then names no file under it. A publicDir() is asked
// about every GET of the app, and nearly all of them are routes: this is
// one system call and no walk through the os.Root (0.7 to 0.9 µs and 9
// allocations of such a request before, 0.3 µs and 1 now). It follows no
// link and only ever says no; what it does not know to be missing goes the
// whole way.
func (c *confined) lacks(first string) bool {
	var st unix.Stat_t
	var err error
	if conn, cerr := c.top.SyscallConn(); cerr == nil {
		cerr = conn.Control(func(fd uintptr) {
			err = unix.Fstatat(int(fd), first, &st, unix.AT_SYMLINK_NOFOLLOW)
		})
		if cerr != nil {
			return false
		}
	}
	return err == unix.ENOENT
}
