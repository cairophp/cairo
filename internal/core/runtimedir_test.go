package core

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// folderAs makes a runtime folder in tmp as a process would have left it:
// with or without the mark, and with its lock held or free.
func folderAs(t *testing.T, tmp, name string, marked, locked bool) string {
	t.Helper()
	dir := filepath.Join(tmp, runtimePrefix+name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "runtime.php"), []byte("<?php"), 0o600); err != nil {
		t.Fatal(err)
	}
	if marked {
		if err := os.WriteFile(filepath.Join(dir, runtimeMark), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if locked {
		held, err := os.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { held.Close() })
		if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A start removes the folder of a process that is gone, and no other: not
// one whose process lives, not one that says nothing of a lock, not what a
// link names, and nothing that only looks like one.
func TestOnlyADeadProcesssRuntimeFolderIsSwept(t *testing.T) {
	tmp := t.TempDir()
	dead := folderAs(t, tmp, "dead", true, false)
	alive := folderAs(t, tmp, "alive", true, true)
	old := folderAs(t, tmp, "old", false, false)
	elsewhere := folderAs(t, t.TempDir(), "elsewhere", true, false)
	link := filepath.Join(tmp, runtimePrefix+"link")
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(tmp, runtimePrefix+"file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(tmp, "another-folder")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, runtimeMark), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if removed := sweepRuntimes(tmp); removed != 1 {
		t.Errorf("%d folders were removed, and one was a dead process's", removed)
	}
	if _, err := os.Stat(dead); !os.IsNotExist(err) {
		t.Errorf("the dead process's folder is still there: %v", err)
	}
	for what, path := range map[string]string{
		"the folder of a process that lives":   filepath.Join(alive, "runtime.php"),
		"a folder with no mark":                filepath.Join(old, "runtime.php"),
		"the folder that a link names":         filepath.Join(elsewhere, "runtime.php"),
		"the link":                             link,
		"a file with a folder's name":          file,
		"a folder of another name with a mark": filepath.Join(other, runtimeMark),
	} {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("%s is gone: %v", what, err)
		}
	}
}

// The folder that a process made is its own while it lives: its lock is
// held from before the mark is written.
func TestARuntimeFolderIsHeldByItsProcess(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, runtimePrefix+"mine")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	holdRuntime(dir)
	t.Cleanup(func() {
		runtimeLock.Close()
		runtimeLock = nil
	})
	if _, err := os.Stat(filepath.Join(dir, runtimeMark)); err != nil {
		t.Fatalf("the folder has no mark: %v", err)
	}
	if removed := sweepRuntimes(tmp); removed != 0 {
		t.Errorf("a sweep removed %d folders, and the only one is held", removed)
	}
	runtimeLock.Close()
	if removed := sweepRuntimes(tmp); removed != 1 {
		t.Errorf("a sweep removed %d folders once the lock was free", removed)
	}
}
