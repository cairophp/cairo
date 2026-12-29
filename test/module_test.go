package test

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/zip"
)

// Cairo is a Go module that others download: the CLI, and an app with
// native functions. Go makes a zip of the repository's files for that and
// refuses names that it cannot carry to every system, such as two that
// differ by letter case alone, so a commit with one can be built here and
// required by nobody.
func TestTheRepositoryIsAModuleThatGoCanDownload(t *testing.T) {
	root := ".."
	out, err := exec.Command("git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Skipf("the files of the repository are asked of git: %v", err)
	}
	var files []zip.File
	for name := range strings.SplitSeq(strings.TrimRight(string(out), "\x00"), "\x00") {
		if _, err := os.Lstat(filepath.Join(root, name)); err == nil { // not one that was just removed
			files = append(files, repoFile{root, name})
		}
	}
	checked, err := zip.CheckFiles(files)
	if err != nil {
		t.Fatalf("go get of this module would fail: %v", err)
	}
	if len(checked.Valid) < 500 {
		t.Fatalf("%d files of the repository were looked at", len(checked.Valid))
	}
}

// repoFile is a file of the repository, for the zip package.
type repoFile struct{ root, name string }

func (f repoFile) Path() string                 { return f.name }
func (f repoFile) Lstat() (os.FileInfo, error)  { return os.Lstat(filepath.Join(f.root, f.name)) }
func (f repoFile) Open() (io.ReadCloser, error) { return os.Open(filepath.Join(f.root, f.name)) }
