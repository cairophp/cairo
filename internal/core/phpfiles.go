package core

/*
#include <stdlib.h>
#include "runtime_files.h"
*/
import "C"

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"github.com/cairophp/cairo/internal/core/php"
)

// The PHP files of the runtime: the core's own, which runtime.php loads
// itself, and those that extensions add, which it learns from cairo_info().
var (
	phpSources = map[string]fs.FS{}  // file name => where the file is embedded
	phpAtStart = []string{}          // extensions' files that every PHP thread loads at start, in this order
	phpOnUse   = map[string]string{} // class => the extension's file that its first use loads
)

func init() {
	own, err := php.Files.ReadDir(".")
	if err != nil {
		panic("core: " + err.Error())
	}
	for _, file := range own {
		phpSources[file.Name()] = php.Files
	}
}

// RegisterPHP adds the file name of files, where an extension embeds its PHP;
// call it from init(). Every PHP thread loads the file at start or, when
// classes are named, on the first use of one of them. A file must load
// without another extension's. The files of all extensions are written next
// to the core's (writeRuntime), so a name can be taken once.
func RegisterPHP(files fs.FS, name string, classes ...string) {
	if _, err := fs.Stat(files, name); err != nil {
		panic("core: RegisterPHP: " + err.Error())
	}
	if _, taken := phpSources[name]; taken {
		panic("core: RegisterPHP: there is a " + name + " in the runtime already")
	}
	phpSources[name] = files
	if len(classes) == 0 {
		phpAtStart = append(phpAtStart, name)
	}
	for _, class := range classes {
		phpOnUse[class] = name
	}
}

// writeRuntime puts the embedded PHP files, the core's and the extensions',
// in one directory of their own, since PHP runs files, and returns the path
// of the one every PHP thread runs.
func writeRuntime() (string, error) {
	made, err := os.MkdirTemp("", runtimePrefix)
	if err != nil {
		return "", err
	}
	holdRuntime(made)
	file, err := fillRuntime(made)
	if err != nil {
		os.RemoveAll(made)
		return "", err
	}
	return file, nil
}

// fillRuntime writes the files into dir and tells PHP's side where they are
// (runtime_files.c), under the directory's real path: the one PHP has for a
// file it loaded from there (__DIR__), which the files name each other by.
func fillRuntime(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err == nil {
		dir, err = filepath.EvalSymlinks(dir)
	}
	if err != nil {
		return "", err
	}
	cdir := C.CString(dir)
	defer C.free(unsafe.Pointer(cdir))
	if !C.cairo_runtime_dir(cdir) {
		return "", fmt.Errorf("the path of the runtime's directory is too long: %s", dir)
	}
	// Opcache leaves out a file that changed in the last seconds
	// (opcache.file_update_protection), and these are read right away: with
	// the time of their writing every PHP thread would compile the runtime
	// itself, with no optimizer and nothing shared.
	old := time.Now().Add(-24 * time.Hour)
	for name, files := range phpSources {
		code, err := fs.ReadFile(files, name)
		if err != nil {
			return "", err
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, code, 0o600); err != nil {
			return "", err
		}
		if err := os.Chtimes(path, old, old); err != nil {
			return "", err
		}
	}
	return filepath.Join(dir, "runtime.php"), nil
}
