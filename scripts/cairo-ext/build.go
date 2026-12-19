package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/cairophp/cairo/phpext"
)

// compiler builds each extension's source into an archive of objects.
type compiler struct {
	src, work  string
	phpConfig  string // the builder's PHP's php-config, with phpize beside it
	cc         string
	cppflags   string // what every file that reads PHP's headers is compiled with
	phpVersion string
	compat     string // a library for configure's test programs
	libs       string // the library flags the binary is linked with
	shared     string // the shared libraries it links, by file name (glibc's)
}

// compiled is one extension, ready to link.
type compiled struct {
	ext     phpext.Extension
	archive string   // its objects
	libs    []string // what its build links it with (-lzstd)
	entry   string   // its module entry's symbol
	files   string   // the hash of an app's folder, before the build
}

func buildCommand(args []string) error {
	var lock string
	c := compiler{cc: envOr("CC", "cc"), cppflags: os.Getenv("PHP_CPU_PATHS")}
	err := flags("build", args, func(fs *flag.FlagSet) {
		fs.StringVar(&lock, "lock", "", "the app's cairo.lock")
		fs.StringVar(&c.src, "src", "", "the sources, as fetch left them")
		fs.StringVar(&c.work, "work", "", "where the objects go (a new folder)")
		fs.StringVar(&c.phpConfig, "php-config", "", "the builder's php-config")
		fs.StringVar(&c.libs, "libs", "", "the library flags that link the binary (-L, -l, archives)")
		fs.StringVar(&c.shared, "shared", "", "the shared libraries it links, by file name (libc.so.6)")
	}, &lock, &c.src, &c.work, &c.phpConfig, &c.libs)
	if err != nil {
		return err
	}
	exts, err := readLock(lock)
	if err != nil {
		return err
	}
	if c.phpVersion, _, err = phpVersion(); err != nil {
		return err
	}
	if err := os.Mkdir(c.work, 0o755); err != nil {
		return err
	}
	if c.compat, err = c.compatLib(); err != nil {
		return err
	}
	var done []compiled
	for _, e := range exts {
		one, err := c.compile(e)
		if err != nil {
			return fmt.Errorf("extension %s: %w", e.Name, err)
		}
		done = append(done, one)
	}
	if err := checkSymbols(c, done); err != nil {
		return err
	}
	return writeLink(c, done)
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// compatLib defines cairo_libpq_poll() for configure's test programs: the
// builder's libpq.a calls it instead of poll() (scripts/build-static.sh),
// and the binary has the real one.
func (c compiler) compatLib() (string, error) {
	dir := filepath.Join(c.work, "compat")
	if err := os.Mkdir(dir, 0o755); err != nil {
		return "", err
	}
	src := filepath.Join(dir, "compat.c")
	code := "#include <poll.h>\nint cairo_libpq_poll(struct pollfd *f, nfds_t n, int t) { return poll(f, n, t); }\n"
	if err := os.WriteFile(src, []byte(code), 0o644); err != nil {
		return "", err
	}
	obj := filepath.Join(dir, "compat.o")
	if err := run(dir, nil, c.cc, "-O2", "-c", src, "-o", obj); err != nil {
		return "", err
	}
	return dir, run(dir, nil, "ar", "rcs", filepath.Join(dir, "libcairo_ext_compat.a"), obj)
}

func (c compiler) compile(e phpext.Extension) (compiled, error) {
	root := filepath.Join(c.src, strings.ToLower(e.Name))
	rel, err := phpext.SourceDir(os.DirFS(root), versionOf(e, c.phpVersion))
	if err != nil {
		return compiled{}, err
	}
	dir := filepath.Join(root, filepath.FromSlash(rel))
	if err := checkOptions(e, root, dir); err != nil {
		return compiled{}, err
	}
	var files string
	if e.Kind() == phpext.Path {
		if files, err = folderHash(root); err != nil {
			return compiled{}, err
		}
	}
	env := []string{
		"CPPFLAGS=" + c.cppflags,
		"LDFLAGS=-L" + c.compat,
		"LIBS=-lcairo_ext_compat",
	}
	phpize := filepath.Join(filepath.Dir(c.phpConfig), "phpize")
	if err := run(dir, env, phpize); err != nil {
		return compiled{}, err
	}
	configure := append([]string{"--with-php-config=" + c.phpConfig}, e.Options...)
	if err := run(dir, env, "./configure", configure...); err != nil {
		return compiled{}, err
	}
	if err := builtIn(dir); err != nil {
		return compiled{}, err
	}
	one, err := c.make(e, dir, env)
	one.files = files
	return one, err
}

// versionOf is the version build-path's {version} stands for: php is the
// PHP's, for one of its own.
func versionOf(e phpext.Extension, php string) string {
	switch e.Kind() {
	case phpext.PIE:
		return e.Version
	case phpext.PECL:
		return e.PECL[strings.LastIndex(e.PECL, "-")+1:]
	case phpext.PHP:
		return php
	}
	return ""
}

// checkOptions refuses an option that the extension does not declare.
func checkOptions(e phpext.Extension, root, dir string) error {
	declared, err := phpext.DeclaredOptions(os.DirFS(dir))
	if err != nil {
		return err
	}
	var meta *phpext.Meta
	if e.Kind() == phpext.PIE {
		m, err := phpext.ReadMeta(os.DirFS(root))
		switch {
		case err == nil:
			meta = &m
		case !errors.Is(err, fs.ErrNotExist):
			return err
		}
	}
	return phpext.CheckDeclared(e.Options, declared, meta)
}

var (
	compileDLRE = regexp.MustCompile(`(?m)^#define COMPILE_DL_\w+ 1$`)
	dlExtRE     = regexp.MustCompile(` -DZEND_COMPILE_DL_EXT=1\b`)
)

// builtIn makes the build one of a built-in extension, as PHP builds its
// own: phpize builds one to load, which defines COMPILE_DL_<NAME> (and with
// it a get_module() and a cache of the thread's globals of its own) and
// compiles it with ZEND_COMPILE_DL_EXT.
func builtIn(dir string) error {
	if err := edit(filepath.Join(dir, "config.h"), compileDLRE, ""); err != nil {
		return err
	}
	return edit(filepath.Join(dir, "Makefile"), dlExtRE, "")
}

func edit(file string, re *regexp.Regexp, with string) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if !re.Match(b) {
		return fmt.Errorf("%s has no %s: not a build of phpize's", filepath.Base(file), re)
	}
	return os.WriteFile(file, re.ReplaceAll(b, []byte(with)), 0o644)
}

// make compiles the objects alone: linking the module that phpize builds
// would need the libraries as shared ones, which a static build has not.
func (c compiler) make(e phpext.Extension, dir string, env []string) (compiled, error) {
	objects, err := makeVar(dir, "shared_objects_%")
	if err != nil {
		return compiled{}, err
	}
	if len(objects) == 0 {
		return compiled{}, errors.New("its Makefile lists no objects")
	}
	jobs := fmt.Sprintf("-j%d", runtime.NumCPU())
	if err := run(dir, env, "make", append([]string{jobs}, objects...)...); err != nil {
		return compiled{}, err
	}
	var pic []string
	for _, lo := range objects {
		obj, err := picObject(filepath.Join(dir, lo))
		if err != nil {
			return compiled{}, err
		}
		pic = append(pic, obj)
	}
	out := filepath.Join(c.work, strings.ToLower(e.Name))
	if err := os.Mkdir(out, 0o755); err != nil {
		return compiled{}, err
	}
	archive := filepath.Join(out, "libcairo_ext_"+strings.ToLower(e.Name)+".a")
	if err := run(dir, nil, "ar", append([]string{"rcs", archive}, pic...)...); err != nil {
		return compiled{}, err
	}
	// The extensions after it may include its headers (redis igbinary's).
	if err := run(dir, env, "make", "install-headers"); err != nil {
		return compiled{}, err
	}
	libs, err := c.libsOf(dir)
	if err != nil {
		return compiled{}, err
	}
	entry, err := moduleEntry(archive, e.Name)
	if err != nil {
		return compiled{}, err
	}
	return compiled{ext: e, archive: archive, libs: libs, entry: entry}, nil
}

// makeVar is the words of the Makefile's variables whose names match the
// pattern, as make itself expands them.
func makeVar(dir, pattern string) ([]string, error) {
	rule := "cairo-ext-print: ; @echo $(foreach v,$(filter " + pattern + ",$(.VARIABLES)),$($(v)))"
	cmd := exec.Command("make", "-s", "--no-print-directory", "--eval", rule, "cairo-ext-print")
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("make: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return strings.Fields(string(out)), nil
}

var picRE = regexp.MustCompile(`(?m)^pic_object='([^']+)'$`)

// picObject is the object that libtool compiled for a .lo.
func picObject(lo string) (string, error) {
	b, err := os.ReadFile(lo)
	if err != nil {
		return "", err
	}
	m := picRE.FindSubmatch(b)
	if m == nil || string(m[1]) == "none" {
		return "", fmt.Errorf("%s names no object", lo)
	}
	return filepath.Join(filepath.Dir(lo), string(m[1])), nil
}

// libsOf is what the extension's build links it with, each flag checked.
func (c compiler) libsOf(dir string) ([]string, error) {
	words, err := makeVar(dir, "%_SHARED_LIBADD")
	if err != nil {
		return nil, err
	}
	extra, err := makeVar(dir, "EXTRA_LIBS")
	if err != nil {
		return nil, err
	}
	for _, w := range extra {
		if w != "-lcairo_ext_compat" && w != "-L"+c.compat {
			words = append(words, w)
		}
	}
	return linkFlags(words)
}

var (
	libNameRE = regexp.MustCompile(`^-l[A-Za-z0-9_+.-]{1,128}$`)
	libDirRE  = regexp.MustCompile(`^-L/[A-Za-z0-9._/+-]{0,255}$`)
	libFileRE = regexp.MustCompile(`^/[A-Za-z0-9._/+-]{1,255}\.a$`)
	rpathRE   = regexp.MustCompile(`^(?:-Wl,-rpath,|-Wl,-rpath=|-Wl,-R|-R)/[A-Za-z0-9._/+-]{0,255}$`)
)

// linkFlags keeps the flags of an extension's build that name a library or
// where one is, and drops a run-time path, which a static binary has no use
// for. Anything else is refused: a linker option from an extension's build
// could redefine what the binary links (-Wl,--defsym).
func linkFlags(words []string) ([]string, error) {
	var keep []string
	seen := map[string]bool{}
	for _, w := range words {
		switch {
		case rpathRE.MatchString(w):
			continue
		case w == "-pthread":
			w = "-lpthread"
		case libNameRE.MatchString(w), libDirRE.MatchString(w), libFileRE.MatchString(w):
		default:
			return nil, fmt.Errorf("its build links with %q, which Cairo does not pass on", w)
		}
		if !seen[w] {
			seen[w] = true
			keep = append(keep, w)
		}
	}
	return keep, nil
}

// run runs a program with its arguments as they are (no shell), in dir,
// with env added to the environment, and its output on Cairo's.
func run(dir string, env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(name), err)
	}
	return nil
}
