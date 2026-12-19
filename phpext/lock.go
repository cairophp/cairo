// Package phpext is what cairo.lock pins of the PHP extensions that the
// builder compiles into a static Cairo binary, and how a pinned source is
// fetched, checked and unpacked. The builder (scripts/cairo-ext, in the
// builder image) and the CLI (cairophp/cli, which writes the pins) both use
// it, so the two cannot read a pin differently.
//
// An extension comes from one of four places: PHP's own source, which the
// builder image keeps (soap, shmop); a package of pecl.php.net, pinned by
// the SHA-256 of its archive; a package of Packagist of the type php-ext,
// PIE's, pinned by its git commit and the hash of its files; or a folder of
// the app's own. Every value of an entry is checked here before anything
// uses it, and a value that reaches a command does so as one argument.
package phpext

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
)

// Extension is an entry of cairo.lock's extensions. An entry that names no
// source is one of PHP's own extensions, from the builder's PHP.
type Extension struct {
	// Name is the module's name, as php -m lists it and its module entry
	// is named (redis: redis_module_entry).
	Name string `json:"name"`
	// PECL is a package of pecl.php.net as name-version, and SHA256 the
	// SHA-256 of its archive.
	PECL   string `json:"pecl,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	// PIE is a Packagist package of the type php-ext (vendor/package) at
	// Version, which is Commit of its repository. URL is the archive of its
	// source, and Files the hash of the files it unpacks to (h1:, as
	// go.sum's): an archive that GitHub makes on the fly can change its
	// bytes, its files cannot.
	PIE     string `json:"pie,omitempty"`
	Version string `json:"version,omitempty"`
	Commit  string `json:"commit,omitempty"`
	URL     string `json:"url,omitempty"`
	Files   string `json:"files,omitempty"`
	// Path is a folder of the app's own, relative to cairo.lock.
	Path string `json:"path,omitempty"`
	// Options are what its configure is given, each one argument.
	Options []string `json:"options,omitempty"`
}

// Kind is where an extension's source comes from.
type Kind string

const (
	PHP  Kind = "php"
	PECL Kind = "pecl"
	PIE  Kind = "pie"
	Path Kind = "path"
)

// Kind says where the source comes from: the fields that are set.
func (e Extension) Kind() Kind {
	switch {
	case e.PECL != "":
		return PECL
	case e.PIE != "":
		return PIE
	case e.Path != "":
		return Path
	}
	return PHP
}

var (
	nameRE     = bound(1, 64, `^[A-Za-z][A-Za-z0-9_]*$`)
	peclRE     = bound(7, 128, `^[A-Za-z][A-Za-z0-9_]*-[0-9]+\.[0-9]+\.[0-9]+(?:[A-Za-z]+[0-9]*)?$`)
	sha256RE   = bound(64, 64, `^[0-9a-f]+$`)
	packageRE  = bound(3, 255, `^[a-z0-9](?:[_.-]?[a-z0-9]+)*/[a-z0-9](?:(?:[_.]|-{1,2})?[a-z0-9]+)*$`)
	pieVerRE   = bound(1, 64, `^v?[0-9]+(?:\.[0-9]+){0,3}(?:[._-]?[A-Za-z]+(?:[.-]?[0-9]+)?)?$`)
	commitRE   = bound(40, 40, `^[0-9a-f]+$`)
	filesRE    = bound(47, 47, `^h1:[A-Za-z0-9+/]+=$`)
	pathCharRE = bound(1, 255, `^[A-Za-z0-9._/-]+$`)
)

// SourceHosts are the hosts a source is fetched from: PECL's and those of
// the repositories that Packagist points to, with the hosts GitHub sends a
// download of a release on to.
var SourceHosts = map[string]bool{
	"pecl.php.net":                         true,
	"api.github.com":                       true,
	"codeload.github.com":                  true,
	"github.com":                           true,
	"objects.githubusercontent.com":        true,
	"release-assets.githubusercontent.com": true,
	"gitlab.com":                           true,
}

// Check says whether every field has its form and the entry names one
// source with all that pins it.
func (e Extension) Check() error {
	if err := CheckName(e.Name); err != nil {
		return err
	}
	err := e.checkSource()
	if err == nil {
		err = CheckOptions(e.Options)
	}
	if err != nil {
		return fmt.Errorf("extension %s: %w", e.Name, err)
	}
	return nil
}

// CheckName says whether name is a module's name, as php -m lists it: a
// letter, then letters, digits and _ (soap, pdo_pgsql).
func CheckName(name string) error {
	if !nameRE.MatchString(name) {
		return fmt.Errorf("%q is not an extension's name: a letter, then letters, digits and _", name)
	}
	return nil
}

// CheckPECL says whether s names a package of pecl.php.net as cairo.yml
// may: by its name (apcu), which is pinned to a version when it is added,
// or as name-version (apcu-5.1.28).
func CheckPECL(s string) error {
	if !nameRE.MatchString(s) && !peclRE.MatchString(s) {
		return fmt.Errorf("%q is not a PECL package: its name, or name-version such as apcu-5.1.28", s)
	}
	return nil
}

// CheckPackage says whether name is a package of Packagist as Composer
// names one: vendor/package, in lowercase.
func CheckPackage(name string) error {
	if !packageRE.MatchString(name) {
		return fmt.Errorf("%q is not a package of Packagist (vendor/package, in lowercase)", name)
	}
	return nil
}

// CheckPath says whether p is a folder inside the app's: relative to it,
// written with slashes, in letters, digits and ._/-.
func CheckPath(p string) error {
	if !pathCharRE.MatchString(p) || !isLocal(p) {
		return fmt.Errorf("%q is not a folder inside the app's (a relative path of letters, digits and ._/-)", p)
	}
	return nil
}

func (e Extension) checkSource() error {
	set := map[string]bool{"pecl": e.PECL != "", "sha256": e.SHA256 != "", "pie": e.PIE != "",
		"version": e.Version != "", "commit": e.Commit != "", "url": e.URL != "", "files": e.Files != "", "path": e.Path != ""}
	own := map[Kind][]string{PHP: nil, PECL: {"pecl", "sha256"}, PIE: {"pie", "version", "commit", "url", "files"}, Path: {"path"}}[e.Kind()]
	for _, key := range own {
		if !set[key] {
			return fmt.Errorf("a %s source needs %s", e.Kind(), key)
		}
		delete(set, key)
	}
	for key, isSet := range set {
		if isSet {
			return fmt.Errorf("%s belongs to no %s source", key, e.Kind())
		}
	}
	switch e.Kind() {
	case PECL:
		if !peclRE.MatchString(e.PECL) {
			return fmt.Errorf("pecl %q is not name-version", e.PECL)
		}
		if !sha256RE.MatchString(e.SHA256) {
			return errors.New("sha256 is not 64 hexadecimal digits")
		}
	case PIE:
		return e.checkPIE()
	case Path:
		return CheckPath(e.Path)
	}
	return nil
}

func (e Extension) checkPIE() error {
	if err := CheckPackage(e.PIE); err != nil {
		return err
	}
	switch {
	case !pieVerRE.MatchString(e.Version):
		return fmt.Errorf("version %q is not a version", e.Version)
	case !commitRE.MatchString(e.Commit):
		return errors.New("commit is not 40 hexadecimal digits")
	case !filesRE.MatchString(e.Files):
		return errors.New("files is not a hash of files (h1:...)")
	}
	return CheckURL(e.URL)
}

// CheckURL says whether a source may be fetched from u: over HTTPS, from a
// host of SourceHosts, with no user and no port.
func CheckURL(u string) error {
	p, err := url.Parse(u)
	if err != nil || p.Scheme != "https" || p.User != nil || p.Port() != "" || p.Opaque != "" || !SourceHosts[p.Hostname()] {
		return fmt.Errorf("url %q is not an https URL of a source host", u)
	}
	return nil
}

// isLocal is a relative path that stays inside the folder it is relative
// to, written with slashes.
func isLocal(p string) bool {
	return p == path.Clean(p) && !path.IsAbs(p) && p != "." && p != ".." && !strings.HasPrefix(p, "../")
}

// CheckAll checks each entry, and that no two have one name: PHP's module
// names are not told apart by case.
func CheckAll(exts []Extension) error {
	if len(exts) > 64 {
		return fmt.Errorf("%d extensions: a build takes 64 at most", len(exts))
	}
	seen := map[string]bool{}
	for _, e := range exts {
		if err := e.Check(); err != nil {
			return err
		}
		key := strings.ToLower(e.Name)
		if seen[key] {
			return fmt.Errorf("extension %s is listed twice", e.Name)
		}
		seen[key] = true
	}
	return nil
}
