package main

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/cairophp/cairo/config"
)

// project is the cairo.yml that cairo serve and cairo php go by, or none
// (nil): the methods answer for both. The file is the one --config or
// CAIRO_CONFIG names, else cairo.yml in the current directory. The runtime
// looks no further up: the CLI (cairo) finds a project's file and names it.
type project struct {
	file *config.File
}

// loadProject is the file of cairo serve: the one named, or cairo.yml here.
func loadProject(named string) (project, error) {
	path := cmp.Or(named, os.Getenv("CAIRO_CONFIG"))
	if path == "" {
		if _, err := os.Stat(config.Name); err != nil {
			return project{}, nil
		}
		path = config.Name
	}
	return loadFile(path)
}

// ownProject is the file of cairo php and cairo admin, which are typed in
// any directory: the one CAIRO_CONFIG names, or cairo.yml here when this
// user or root owns it. A file another user could write would choose the
// php.ini and the code that runs before the script.
func ownProject() (project, error) {
	if path := os.Getenv("CAIRO_CONFIG"); path != "" {
		return loadFile(path)
	}
	f, err := openOwn(config.Name)
	if errors.Is(err, fs.ErrNotExist) {
		return project{}, nil
	}
	if err != nil {
		return project{}, err
	}
	defer f.Close()
	file, err := config.Read(f)
	if err != nil {
		return project{}, err
	}
	_ = os.Setenv("CAIRO_CONFIG", file.Path)
	return project{file}, nil
}

// openOwn opens name when this user or root owns it: a link must be theirs
// too, and the owner is read from the file that was opened, whose bytes are
// the ones parsed, so nothing can take its place between the check and the
// read. It does not wait on a FIFO.
func openOwn(name string) (*os.File, error) {
	link, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !ours(link) {
		return nil, fmt.Errorf("%s here belongs to another user: name it with CAIRO_CONFIG to use it", name)
	}
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && (!info.Mode().IsRegular() || !ours(info)) {
		err = fmt.Errorf("%s here is not a file of this user's: name it with CAIRO_CONFIG to use it", name)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// ours says whether this user or root owns what info describes.
func ours(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && (int(st.Uid) == os.Getuid() || st.Uid == 0)
}

// namedProject is the file of the binary run as PHP (the name php, or
// PHP's own arguments): only the one CAIRO_CONFIG names, as PHP reads no
// php.ini from the directory it runs in. cairo serve and cairo php name
// theirs there for the PHP they start.
func namedProject() (project, error) {
	if path := os.Getenv("CAIRO_CONFIG"); path != "" {
		return loadFile(path)
	}
	return project{}, nil
}

// loadFile reads the file at path and names it in CAIRO_CONFIG, so a PHP
// that the app starts (PHP_BINARY) goes by it too.
func loadFile(path string) (project, error) {
	f, err := config.Load(path)
	if err != nil {
		return project{}, err
	}
	if abs, err := filepath.Abs(path); err == nil {
		_ = os.Setenv("CAIRO_CONFIG", abs)
	}
	return project{f}, nil
}

// warnVersions says when the file names another Cairo than this one: the
// CLI runs the version the project pins, but a runtime started by hand may
// be any.
func (p project) warnVersions(log *slog.Logger) {
	if p.file == nil || p.file.Cairo == "" || version == "dev" {
		return
	}
	want, have := strings.TrimPrefix(p.file.Cairo, "v"), strings.TrimPrefix(version, "v")
	if have != want && !strings.HasPrefix(have, want+".") {
		log.Warn("cairo.yml names another Cairo version", "file", p.file.Path, "cairo", p.file.Cairo, "running", version)
	}
}

// entry is the file cairo serve runs when it is named nowhere else.
func (p project) entry() string {
	if p.file == nil {
		return ""
	}
	return p.file.App.Entry
}

// duration is the file's d where the flag of that name was not given.
func (p project) duration(fs *flag.FlagSet, name string, flagged time.Duration, d *config.Duration) time.Duration {
	if d == nil || given(fs, name) {
		return flagged
	}
	return time.Duration(*d)
}

// ini is the php.ini of the server: the one --php-ini or CAIRO_PHP_INI
// names; else, with a cairo.yml, the file's php_ini or none at all, never
// what $PHPRC or PHP's search finds; else PHP's search. The file's ini
// settings come after the php.ini, whichever it is.
func (p project) ini(flagged string) (path string, none bool, lines string) {
	if p.file == nil {
		return flagged, false, ""
	}
	path = cmp.Or(flagged, p.file.PHPIni)
	return path, path == "", p.file.INILines()
}

// listen gives the file's first HTTP server the address of --listen, and
// reports whether it did: a flag comes before the file.
func (p project) listen(addr string) bool {
	if p.file == nil || len(p.file.HTTP) == 0 || addr == "" {
		return false
	}
	p.file.HTTP[0].Listen = addr
	return true
}

// declaration is what the App of each thread starts from.
func (p project) declaration() map[string]any {
	if p.file == nil {
		return nil
	}
	return p.file.Declaration()
}

// settings is the files whose change only a new process serves: the
// runtime read them before PHP started.
func (p project) settings() []string {
	if p.file == nil {
		return nil
	}
	files := []string{p.file.Path}
	if p.file.PHPIni != "" {
		files = append(files, p.file.PHPIni)
	}
	return files
}

func given(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) { found = found || f.Name == name })
	return found
}

// limit is one of the file's limits, nil with no file.
func limit(p project, of func(config.Limits) *config.Duration) *config.Duration {
	if p.file == nil {
		return nil
	}
	return of(p.file.Limits)
}
