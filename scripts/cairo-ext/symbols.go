package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// defs is what a file defines of the symbols a link shares: name to whether
// every definition of it there is weak.
type defs map[string]bool

// library is a file the binary is linked with besides the extensions.
type library struct {
	file string
	defs defs
}

// reserved are the prefixes of Cairo's own C symbols and of cgo's.
var reserved = []string{"cairo_", "_cgo_", "x_cgo_"}

// checkSymbols refuses an extension that defines a symbol that the rest of
// the binary defines too: another extension, PHP, a library of the link,
// libc. The linker keeps one of two such definitions without a word where
// the other is in an archive or a shared library (a copy of zlib that an
// extension bundles would serve PHP's calls too), so each extension's
// archive is compared with each of them first. A weak definition of the
// extension's, which gives way (C++'s templates and inline functions), may
// share its name with any.
func checkSymbols(c compiler, done []compiled) error {
	libs, err := c.linked(done)
	if err != nil {
		return err
	}
	var clashes []string
	var earlier []library
	for _, one := range done {
		mine, err := symbols(one.archive, false)
		if err != nil {
			return err
		}
		clashes = append(clashes, clashesOf(one.ext.Name, mine, libs, earlier)...)
		earlier = append(earlier, library{file: "extension " + one.ext.Name, defs: mine})
	}
	if len(clashes) == 0 {
		return nil
	}
	slices.Sort(clashes)
	if len(clashes) > 20 {
		clashes = append(clashes[:20], fmt.Sprintf("and %d more", len(clashes)-20))
	}
	return fmt.Errorf("two definitions of a symbol, of which the linker would keep one:\n  %s", strings.Join(clashes, "\n  "))
}

func clashesOf(name string, mine defs, libs, earlier []library) []string {
	var out []string
	for sym, weak := range mine {
		if hasReservedPrefix(sym) {
			out = append(out, fmt.Sprintf("extension %s defines %s, a name of Cairo's own", name, sym))
			continue
		}
		for _, l := range earlier {
			// Between two extensions a strong one on either side decides.
			if otherWeak, ok := l.defs[sym]; ok && !(weak && otherWeak) {
				out = append(out, fmt.Sprintf("extension %s and %s both define %s", name, l.file, sym))
			}
		}
		if weak {
			continue
		}
		for _, l := range libs {
			if _, ok := l.defs[sym]; ok {
				out = append(out, fmt.Sprintf("extension %s defines %s, which %s defines too", name, sym, l.file))
			}
		}
	}
	return out
}

func hasReservedPrefix(sym string) bool {
	for _, p := range reserved {
		if strings.HasPrefix(sym, p) {
			return true
		}
	}
	return false
}

// symbols is what a file defines, by nm: an archive or an object, or a
// shared library's dynamic symbols.
func symbols(file string, dynamic bool) (defs, error) {
	args := []string{"-g", "-P", "--defined-only"}
	if dynamic {
		args = append(args, "-D")
	}
	cmd := exec.Command(envOr("NM", "nm"), append(args, file)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("nm %s: %v: %s", file, err, strings.TrimSpace(stderr.String()))
	}
	return parseSymbols(out), nil
}

// parseSymbols reads nm's portable format: "name type value size" a line,
// and a line that names an archive's member.
func parseSymbols(out []byte) defs {
	d := defs{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || len(f[1]) != 1 {
			continue
		}
		name := f[0]
		if i := strings.IndexByte(name, '@'); i > 0 {
			name = name[:i] // a version of a shared library's symbol (memcpy@@GLIBC_2.14)
		}
		weak := strings.ContainsAny(f[1], "WwVv")
		if prev, ok := d[name]; ok {
			weak = weak && prev
		}
		d[name] = weak
	}
	return d
}

// linked is what the binary links besides the extensions: the libraries
// of -libs, each as the archive the linker takes for it, those that the
// extensions' own builds link, the shared libraries of -shared, and the
// compiler's own.
func (c compiler) linked(done []compiled) ([]library, error) {
	flags := strings.Fields(c.libs)
	for _, one := range done {
		flags = append(flags, one.libs...)
	}
	files, err := c.archives(flags)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"libgcc.a", "libgcc_eh.a"} {
		if f, ok := c.compilerFile(name); ok {
			files = append(files, f)
		}
	}
	var libs []library
	seen := map[string]bool{}
	add := func(file string, dynamic bool) error {
		if seen[file] {
			return nil
		}
		seen[file] = true
		d, err := symbols(file, dynamic)
		if err == nil {
			libs = append(libs, library{file: filepath.Base(file), defs: d})
		}
		return err
	}
	for _, f := range files {
		if err := add(f, false); err != nil {
			return nil, err
		}
	}
	for _, name := range strings.Fields(c.shared) {
		f, ok := name, filepath.IsAbs(name)
		if !ok {
			f, ok = c.compilerFile(name)
		}
		if !ok {
			return nil, fmt.Errorf("the binary links %s, which the compiler does not find", name)
		}
		if err := add(f, true); err != nil {
			return nil, err
		}
	}
	return libs, nil
}

var libFlagRE = regexp.MustCompile(`^-l(:?)(.+)$`)

// archives is the archive that each library flag names: -lNAME is
// libNAME.a in the directories of -L, then in the compiler's, as a static
// link takes it; -l:FILE is that file; a path is itself.
func (c compiler) archives(flags []string) ([]string, error) {
	var dirs, files []string
	for _, f := range flags {
		if strings.HasPrefix(f, "-L") {
			dirs = append(dirs, strings.TrimPrefix(f, "-L"))
		}
	}
	for _, f := range flags {
		var file string
		switch m := libFlagRE.FindStringSubmatch(f); {
		case m != nil && m[1] == ":":
			file = m[2]
		case m != nil:
			file = "lib" + m[2] + ".a"
		case strings.HasPrefix(f, "/") && strings.HasSuffix(f, ".a"):
			files = append(files, f)
			continue
		default:
			continue // -L, -Wl,..., -pthread
		}
		path, ok := findIn(dirs, file)
		if !ok {
			path, ok = c.compilerFile(file)
		}
		if !ok {
			return nil, fmt.Errorf("the binary links %s, and no %s was found", f, file)
		}
		files = append(files, path)
	}
	return files, nil
}

func findIn(dirs []string, file string) (string, bool) {
	for _, d := range dirs {
		p := filepath.Join(d, file)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p, true
		}
	}
	return "", false
}

// compilerFile is where the compiler finds a library file of its own, or
// of the system's: it names the file back when it finds none.
func (c compiler) compilerFile(name string) (string, bool) {
	out, err := exec.Command(c.cc, "-print-file-name="+name).Output()
	if err != nil {
		return "", false
	}
	p := strings.TrimSpace(string(out))
	if !filepath.IsAbs(p) {
		return "", false
	}
	st, err := os.Stat(p)
	return filepath.Clean(p), err == nil && st.Mode().IsRegular()
}

var entryRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}_module_entry$`)

// zendRefused is why a Zend extension is not built in: PHP starts one as a
// zend_extension, which a list of modules cannot.
const zendRefused = "it is a Zend extension (zend_extension_entry), which Cairo's static binary does not build in: the Debian image and the glibc binary load it as a file"

// moduleEntry is the symbol of the extension's module entry, the struct by
// which PHP registers it: NAME_module_entry, or else the one module entry
// its archive defines. An archive that defines a Zend extension's entry is
// refused.
func moduleEntry(archive, name string) (string, error) {
	cmd := exec.Command(envOr("NM", "nm"), "-g", "-P", "--defined-only", archive)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("nm %s: %w", archive, err)
	}
	// Every line is read before one is chosen: nm sorts by name, so a
	// module entry can come before zend_extension_entry (Xdebug has both).
	var found []string
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "zend_extension_entry" {
			return "", errors.New(zendRefused)
		}
		if len(f) >= 3 && entryRE.MatchString(f[0]) && strings.ContainsAny(f[1], "DR") && !slices.Contains(found, f[0]) {
			found = append(found, f[0])
		}
	}
	if own := strings.ToLower(name) + "_module_entry"; slices.Contains(found, own) {
		return own, nil
	}
	if len(found) != 1 {
		return "", fmt.Errorf("its objects define no %s_module_entry, and %d other module entries (%s): which one is it?",
			strings.ToLower(name), len(found), strings.Join(found, ", "))
	}
	return found[0], nil
}
