package config

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/cairophp/cairo/phpext"
)

// Build is what the CLI builds into the app's own runtime. The runtime
// reads none of it, and checks it as it checks the rest of the file.
type Build struct {
	Extensions []string `yaml:"extensions"` // PHP's own, compiled in
	PECL       []string `yaml:"pecl"`       // name or name-version
	PIE        []PIE    `yaml:"pie"`        // Packagist packages of the type php-ext
	Folders    []Folder `yaml:"folders"`    // extensions in the app's own folders
	APK        []string `yaml:"apk"`        // Alpine packages the static build needs
	Go         []string `yaml:"go"`         // module@version or a directory
	Rust       string   `yaml:"rust"`       // a Cargo package's directory
}

// PIE is a package that PIE would install: the newest version of Package
// that Version allows (a Composer constraint such as ^6.3; none: any),
// built with Options. cairo ext add pins it in cairo.lock.
type PIE struct {
	Package string   `yaml:"package"`
	Version string   `yaml:"version"`
	Options []string `yaml:"options"` // configure's: --enable-x, --with-x=value
}

// Folder is an extension whose source is a folder of the app's, written as
// cairo.lock has it: relative to the app, with slashes.
type Folder struct {
	Path    string   `yaml:"path"`
	Options []string `yaml:"options"`
}

// apkRE is an Alpine package's name, which abuild keeps to lowercase: no
// version, repository tag or option of apk's own. Its length is checked
// apart: a counted repetition is compiled into as many states.
var apkRE = regexp.MustCompile(`^[a-z0-9][a-z0-9+._-]*$`)

// maxExtensions is what one build compiles at most (phpext.CheckAll).
const maxExtensions = 64

func (f *File) checkBuild() error {
	b := &f.Build
	if n := len(b.Extensions) + len(b.PECL) + len(b.PIE) + len(b.Folders); n > maxExtensions {
		return f.at("build", "%d extensions: a build takes %d at most", n, maxExtensions)
	}
	for _, list := range []struct {
		key   string
		items []string
		check func(string) error
	}{
		{"build.extensions", b.Extensions, phpext.CheckName},
		{"build.pecl", b.PECL, phpext.CheckPECL},
		{"build.apk", b.APK, checkAPK},
		{"build.go", b.Go, checkModule},
	} {
		for i, item := range list.items {
			if err := list.check(item); err != nil {
				return f.at(fmt.Sprintf("%s[%d]", list.key, i), "%v", err)
			}
		}
	}
	for i, p := range b.PIE {
		if err := f.checkPIE(fmt.Sprintf("build.pie[%d]", i), p); err != nil {
			return err
		}
	}
	for i, d := range b.Folders {
		at := fmt.Sprintf("build.folders[%d]", i)
		if err := f.checkRequired(at, "path", d.Path, phpext.CheckPath); err != nil {
			return err
		}
		if err := phpext.CheckOptions(d.Options); err != nil {
			return f.at(at+".options", "%v", err)
		}
	}
	return nil
}

func (f *File) checkPIE(at string, p PIE) error {
	if err := f.checkRequired(at, "package", p.Package, phpext.CheckPackage); err != nil {
		return err
	}
	if p.Version != "" {
		if _, err := phpext.ParseConstraint(p.Version); err != nil {
			return f.at(at+".version", "want a version or a constraint such as ^6.3: %v", err)
		}
	}
	if err := phpext.CheckOptions(p.Options); err != nil {
		return f.at(at+".options", "%v", err)
	}
	return nil
}

// checkRequired checks the setting key of the list item at, which the
// item must have.
func (f *File) checkRequired(at, key, value string, check func(string) error) error {
	if value == "" {
		return f.at(at, "name its %s", key)
	}
	if err := check(value); err != nil {
		return f.at(at+"."+key, "%v", err)
	}
	return nil
}

func checkAPK(name string) error {
	if len(name) > 128 || !apkRE.MatchString(name) {
		return fmt.Errorf("%q is not an Alpine package's name (lowercase letters, digits and +._-)", name)
	}
	return nil
}

func checkModule(m string) error {
	if m == "" || strings.ContainsAny(m, " \t\n\"'`$;&|<>") {
		return fmt.Errorf("want module@version or a directory, got %q", m)
	}
	return nil
}
