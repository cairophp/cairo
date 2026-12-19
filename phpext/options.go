package phpext

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"strings"
)

// optionRE is a configure option as an entry may give one: --enable-x,
// --disable-x, --with-x or --without-x, and a value of plain characters for
// enable and with. configure reads it as one argument; the characters keep
// a value from meaning anything to the scripts that read it.
var optionRE = lazy(`^--(enable|disable|with|without)-([a-z0-9][a-z0-9_-]*)(?:(=)([A-Za-z0-9._/+-]*))?$`)

type option struct {
	verb, feature string
	hasValue      bool
}

func parseOption(s string) (option, error) {
	m := optionRE.re().FindStringSubmatch(s)
	if m == nil || len(m[2]) > 64 || len(m[4]) > 255 {
		return option{}, fmt.Errorf("option %q is not --enable-, --disable-, --with- or --without- a feature, with a value of letters, digits and ._/+-", s)
	}
	o := option{verb: m[1], feature: m[2], hasValue: m[3] != ""}
	if o.hasValue && (o.verb == "disable" || o.verb == "without") {
		return option{}, fmt.Errorf("option %q: --%s- takes no value", s, o.verb)
	}
	return o, nil
}

// switchOf is what declares the option: PHP_ARG_ENABLE takes --enable and
// --disable, PHP_ARG_WITH --with and --without.
func (o option) switchOf() string {
	if o.verb == "enable" || o.verb == "disable" {
		return "enable"
	}
	return "with"
}

// CheckOptions says whether each option has a form that configure may be
// given and no two set one feature. Whether the extension declares them is
// checked with its source (CheckDeclared).
func CheckOptions(opts []string) error {
	if len(opts) > 32 {
		return fmt.Errorf("%d options: 32 at most", len(opts))
	}
	seen := map[string]bool{}
	for _, s := range opts {
		o, err := parseOption(s)
		if err != nil {
			return err
		}
		key := o.switchOf() + " " + o.feature
		if seen[key] {
			return fmt.Errorf("option %q sets a feature that another option sets", s)
		}
		seen[key] = true
	}
	return nil
}

// m4ArgRE is a declaration of an option in an extension's m4 files:
// PHP_ARG_ENABLE([redis-igbinary], ...), PHP_ARG_WITH(imagick, ...), or
// autoconf's own AC_ARG_ENABLE and AC_ARG_WITH.
var m4ArgRE = lazy(`\b(?:PHP|AC)_ARG_(ENABLE|WITH)\(\s*\[?\s*([A-Za-z0-9_-]+)\s*\]?\s*,`)

// Limits of what is read of an extension's m4 files.
const (
	maxM4Files = 256
	maxM4Size  = 1 << 20
)

// DeclaredOptions reads what the m4 files of an extension's source (src, its
// directory with config.m4) declare: "enable redis-igbinary", "with
// imagick". It is what the extension's configure knows, whatever its
// metadata says.
func DeclaredOptions(src fs.FS) (map[string]bool, error) {
	declared := map[string]bool{}
	files := 0
	err := fs.WalkDir(src, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(name, ".m4") {
			return err
		}
		if files++; files > maxM4Files {
			return fmt.Errorf("more than %d m4 files", maxM4Files)
		}
		return readM4(src, name, declared)
	})
	return declared, err
}

func readM4(src fs.FS, name string, declared map[string]bool) error {
	f, err := src.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 0, 64<<10), maxM4Size)
	for scan.Scan() {
		for _, m := range m4ArgRE.re().FindAllStringSubmatch(scan.Text(), -1) {
			declared[strings.ToLower(m[1])+" "+strings.ToLower(m[2])] = true
		}
	}
	if errors.Is(scan.Err(), bufio.ErrTooLong) {
		return fmt.Errorf("%s has a line past %d bytes", name, maxM4Size)
	}
	return scan.Err()
}

// CheckDeclared refuses an option that the extension does not declare: in
// its m4 files (declared, from DeclaredOptions) and, for a PIE package,
// among the configure-options of its metadata, which also say whether one
// takes a value (PIE's own rule). meta is nil for the other kinds.
func CheckDeclared(opts []string, declared map[string]bool, meta *Meta) error {
	for _, s := range opts {
		o, err := parseOption(s)
		if err != nil {
			return err
		}
		if !declared[o.switchOf()+" "+o.feature] {
			return fmt.Errorf("option %s is not one that the extension's configure declares", s)
		}
		if meta == nil {
			continue
		}
		known, needsValue := meta.option(o.verb + "-" + o.feature)
		switch {
		case !known:
			return fmt.Errorf("option %s is not among the configure-options of the package", s)
		case needsValue && !o.hasValue:
			return fmt.Errorf("option %s needs a value (%s=...)", s, s)
		case !needsValue && o.hasValue:
			return fmt.Errorf("option %s takes no value", s)
		}
	}
	return nil
}
