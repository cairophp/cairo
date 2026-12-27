package core

import (
	"log/slog"
	"os"
	"strings"
	"syscall"
)

// The runtime's folder is removed by the process that made it as it stops. A
// process that is killed or crashes removes nothing, so the folder says
// itself whether its process lives: the process locks it for its life, and a
// start removes the folders whose lock is free.

const (
	runtimePrefix = "cairo-runtime-"
	// The mark of a folder that is locked for its process's life. It is
	// written once the lock is held, so a folder that has it and a free
	// lock is a dead process's. A folder without it is never removed: a
	// server of a version that locked nothing may still run from it.
	runtimeMark = ".held"
)

// runtimeLock keeps the folder's lock: the system frees it with the process.
var runtimeLock *os.File

// holdRuntime locks dir and marks it. Where the file system has no locks the
// folder gets no mark, and nobody removes it but its own process.
func holdRuntime(dir string) {
	held, err := os.Open(dir)
	if err != nil {
		return
	}
	if syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		held.Close()
		return
	}
	mark, err := os.OpenFile(dir+"/"+runtimeMark, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		held.Close()
		return
	}
	mark.Close()
	if runtimeLock != nil {
		runtimeLock.Close()
	}
	runtimeLock = held
}

// sweepLeftRuntimes removes the folders that dead servers left in the
// temporary directory. A start runs it beside its own work.
func sweepLeftRuntimes(logger *slog.Logger) {
	if removed := sweepRuntimes(os.TempDir()); removed > 0 {
		logger.Info("removed the runtime folders of servers that ended without stopping", "folders", removed)
	}
}

// sweepRuntimes removes the runtime folders in dir that processes of this
// user left without stopping, and says how many. It reads the directory a
// part at a time: a temporary directory can hold any number of entries.
func sweepRuntimes(dir string) int {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0
	}
	defer root.Close()
	list, err := root.Open(".")
	if err != nil {
		return 0
	}
	defer list.Close()
	removed := 0
	for {
		entries, err := list.ReadDir(256)
		for _, entry := range entries {
			if entry.IsDir() && strings.HasPrefix(entry.Name(), runtimePrefix) && sweepRuntime(root, entry.Name()) {
				removed++
			}
		}
		if err != nil {
			return removed
		}
	}
}

// sweepRuntime removes one folder if it is a dead process's: a directory of
// this user, no link, with the mark, whose lock this call got. The name is
// looked up again once the lock is held, because another start may have
// removed the folder meanwhile and a new server may have the name.
func sweepRuntime(root *os.Root, name string) bool {
	folder, err := root.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false
	}
	defer folder.Close()
	opened, err := folder.Stat()
	if err != nil {
		return false
	}
	if owner, ok := opened.Sys().(*syscall.Stat_t); !ok || owner.Uid != uint32(os.Geteuid()) {
		return false
	}
	if syscall.Flock(int(folder.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return false // its process lives
	}
	named, err := root.Lstat(name)
	if err != nil || !os.SameFile(opened, named) {
		return false
	}
	if _, err := root.Lstat(name + "/" + runtimeMark); err != nil {
		return false
	}
	// The mark goes last: a removal that is cut short leaves a folder that
	// the next start still knows.
	files, err := folder.ReadDir(-1)
	if err != nil {
		return false
	}
	for _, file := range files {
		if file.Name() != runtimeMark && root.RemoveAll(name+"/"+file.Name()) != nil {
			return false
		}
	}
	return root.Remove(name+"/"+runtimeMark) == nil && root.Remove(name) == nil
}
