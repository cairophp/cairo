package phpext

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"
)

// Meta is what a PIE package says of itself, in its composer.json and so in
// Packagist's metadata: its type, the PHP it needs and its php-ext section.
type Meta struct {
	Name    string            `json:"name"`
	Type    string            `json:"type"`
	Require map[string]string `json:"require"`
	PHPExt  PHPExt            `json:"php-ext"`
}

// PHPExt is the php-ext section, as PIE reads it.
type PHPExt struct {
	ExtensionName     string            `json:"extension-name"`
	SupportZTS        *bool             `json:"support-zts"`
	ConfigureOptions  []ConfigureOption `json:"configure-options"`
	BuildPath         string            `json:"build-path"`
	DownloadURLMethod Methods           `json:"download-url-method"`
	OSFamilies        []string          `json:"os-families"`
	OSFamiliesExclude []string          `json:"os-families-exclude"`
}

// ConfigureOption is an option that the package lets ./configure be given.
type ConfigureOption struct {
	Name       string `json:"name"`
	NeedsValue bool   `json:"needs-value"`
}

// Methods is download-url-method: a list, or one method as a string.
type Methods []string

func (m *Methods) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*m = Methods{one}
		return nil
	}
	var list []string
	if err := json.Unmarshal(b, &list); err != nil {
		return fmt.Errorf("download-url-method is neither a string nor a list of them")
	}
	*m = list
	return nil
}

// The download methods of a source: Composer's archive of the commit, and
// an archive of the release's own.
const (
	ComposerDefault   = "composer-default"
	PrePackagedSource = "pre-packaged-source"
)

// Extension is the name of the module: extension-name, or the package's
// name without its vendor.
func (m Meta) Extension() string {
	if m.PHPExt.ExtensionName != "" {
		return m.PHPExt.ExtensionName
	}
	_, name, _ := strings.Cut(m.Name, "/")
	return name
}

// Methods are the download methods in PIE's order; composer-default where
// none is named.
func (m Meta) Methods() []string {
	if len(m.PHPExt.DownloadURLMethod) == 0 {
		return []string{ComposerDefault}
	}
	return m.PHPExt.DownloadURLMethod
}

// Check refuses a package that cannot be compiled into a static binary of
// the PHP php: a Zend extension or no extension at all, one that is not
// thread-safe or not for Linux, one for another PHP, one that ships only
// binaries, a name that is not an extension's, and a build path that
// leaves the source.
func (m Meta) Check(php Version) error {
	switch m.Type {
	case "php-ext":
	case "php-ext-zend":
		return fmt.Errorf("%s is a Zend extension (type php-ext-zend), which Cairo's static binary does not build in: the Debian image and the glibc binary load it as a file", m.Name)
	default:
		return fmt.Errorf("%s is no PHP extension (its type is %q, not php-ext)", m.Name, m.Type)
	}
	if !nameRE.MatchString(m.Extension()) {
		return fmt.Errorf("%s: %q is not an extension's name", m.Name, m.Extension())
	}
	if z := m.PHPExt.SupportZTS; z != nil && !*z {
		return fmt.Errorf("%s does not support thread-safe PHP (support-zts is false), which Cairo is", m.Name)
	}
	if err := m.checkOS(); err != nil {
		return err
	}
	if err := m.checkPHP(php); err != nil {
		return err
	}
	if bp := m.PHPExt.BuildPath; bp != "" && !isLocal(path.Clean(bp)) {
		return fmt.Errorf("%s: build-path %q leaves the package", m.Name, bp)
	}
	for _, method := range m.Methods() {
		if method == ComposerDefault || method == PrePackagedSource {
			return nil
		}
	}
	return fmt.Errorf("%s ships no source to build (download-url-method %v)", m.Name, m.Methods())
}

func (m Meta) checkOS() error {
	families := m.PHPExt.OSFamilies
	if len(families) > 0 && !contains(families, "linux") {
		return fmt.Errorf("%s is not for Linux (os-families %v)", m.Name, families)
	}
	if contains(m.PHPExt.OSFamiliesExclude, "linux") {
		return fmt.Errorf("%s is not for Linux (os-families-exclude %v)", m.Name, m.PHPExt.OSFamiliesExclude)
	}
	return nil
}

func (m Meta) checkPHP(php Version) error {
	need, ok := m.Require["php"]
	if !ok {
		return nil
	}
	c, err := ParseConstraint(need)
	if err != nil {
		return fmt.Errorf("%s: require php: %w", m.Name, err)
	}
	if !c.Allows(php) {
		return fmt.Errorf("%s needs PHP %s", m.Name, need)
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// option is the configure option of that name, and whether it needs a value.
func (m Meta) option(name string) (known, needsValue bool) {
	for _, o := range m.PHPExt.ConfigureOptions {
		if o.Name == name {
			return true, o.NeedsValue
		}
	}
	return false, false
}

// BuildPath is the build-path, with {version} replaced, or "" for the root.
func (m Meta) BuildPath(version string) string {
	return strings.ReplaceAll(m.PHPExt.BuildPath, "{version}", version)
}
