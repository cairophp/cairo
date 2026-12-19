package phpext

import (
	"encoding/json"
	"strings"
	"testing"
)

func readMeta(t *testing.T, s string) Meta {
	t.Helper()
	var m Meta
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMetaCheck(t *testing.T) {
	php, _ := ParseVersion("8.6.0")
	ok := []string{
		`{"name": "phpredis/phpredis", "type": "php-ext", "require": {"php": ">= 7.4.0"}, "php-ext": {"extension-name": "redis"}}`,
		`{"name": "apcu/apcu", "type": "php-ext", "php-ext": {"support-zts": true, "os-families": ["linux", "darwin"]}}`,
		`{"name": "mongodb/mongodb-extension", "type": "php-ext", "require": {"php": ">=8.2,<8.7"}, "php-ext": {"extension-name": "mongodb", "download-url-method": "pre-packaged-source"}}`,
		`{"name": "a/b", "type": "php-ext", "php-ext": {"download-url-method": ["pre-packaged-binary", "composer-default"], "build-path": "ext"}}`,
		`{"name": "a/b", "type": "php-ext", "php-ext": {"os-families-exclude": ["windows"]}}`,
	}
	for _, s := range ok {
		if err := readMeta(t, s).Check(php); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	refused := map[string]string{
		"Zend":             `{"name": "xdebug/xdebug", "type": "php-ext-zend"}`,
		"a library":        `{"name": "monolog/monolog", "type": "library"}`,
		"NTS only":         `{"name": "a/b", "type": "php-ext", "php-ext": {"support-zts": false}}`,
		"Windows only":     `{"name": "a/b", "type": "php-ext", "php-ext": {"os-families": ["windows"]}}`,
		"not Linux":        `{"name": "a/b", "type": "php-ext", "php-ext": {"os-families-exclude": ["linux"]}}`,
		"older PHP":        `{"name": "a/b", "type": "php-ext", "require": {"php": ">=8.1 <8.6"}}`,
		"unreadable PHP":   `{"name": "a/b", "type": "php-ext", "require": {"php": "dev-main"}}`,
		"binaries only":    `{"name": "a/b", "type": "php-ext", "php-ext": {"download-url-method": ["pre-packaged-binary"]}}`,
		"a path above":     `{"name": "a/b", "type": "php-ext", "php-ext": {"build-path": "../x"}}`,
		"an absolute path": `{"name": "a/b", "type": "php-ext", "php-ext": {"build-path": "/x"}}`,
		"a name with -":    `{"name": "a/my-ext", "type": "php-ext"}`,
	}
	for name, s := range refused {
		if err := readMeta(t, s).Check(php); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	err := readMeta(t, refused["Zend"]).Check(php)
	if !strings.Contains(err.Error(), "Zend") {
		t.Errorf("the message does not say why: %v", err)
	}
}

func TestMetaNames(t *testing.T) {
	if got := readMeta(t, `{"name": "myvendor/myext"}`).Extension(); got != "myext" {
		t.Errorf("got %q", got)
	}
	m := readMeta(t, `{"name": "a/b", "php-ext": {"build-path": "myext-{version}"}}`)
	if got := m.BuildPath("1.2.3"); got != "myext-1.2.3" {
		t.Errorf("got %q", got)
	}
	if got := m.Methods(); len(got) != 1 || got[0] != ComposerDefault {
		t.Errorf("got %v", got)
	}
}
