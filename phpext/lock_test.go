package phpext

import (
	"strings"
	"testing"
)

const (
	testSum    = "ca9c1820810a168786f8048a4c3f8c9e3fd941407ad1553259fb2e30b5f057bf"
	testCommit = "a56db95f3b6add7180ae810f9d2aa1754b9f6426"
	testFiles  = "h1:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU="
)

func pieEntry() Extension {
	return Extension{Name: "redis", PIE: "phpredis/phpredis", Version: "6.3.0", Commit: testCommit,
		URL: "https://api.github.com/repos/phpredis/phpredis/zipball/" + testCommit, Files: testFiles,
		Options: []string{"--enable-redis-zstd", "--with-libzstd=/usr"}}
}

func TestCheckTakesEachKind(t *testing.T) {
	for _, e := range []Extension{
		{Name: "shmop"},
		{Name: "apcu", PECL: "apcu-5.1.28", SHA256: testSum},
		{Name: "igbinary", PECL: "igbinary-3.2.17RC1", SHA256: testSum},
		pieEntry(),
		{Name: "billing", Path: "ext/billing"},
	} {
		if err := e.Check(); err != nil {
			t.Errorf("%+v: %v", e, err)
		}
	}
}

func TestCheckRefuses(t *testing.T) {
	tests := map[string]func(*Extension){
		"a name with a dash":     func(e *Extension) { e.Name = "my-ext" },
		"a name with a space":    func(e *Extension) { e.Name = "redis x" },
		"no commit":              func(e *Extension) { e.Commit = "" },
		"a short commit":         func(e *Extension) { e.Commit = "a56db95" },
		"a branch for a commit":  func(e *Extension) { e.Commit = "develop" },
		"no hash of files":       func(e *Extension) { e.Files = "" },
		"a hash of another kind": func(e *Extension) { e.Files = "sha256:" + testSum },
		"a URL over http":        func(e *Extension) { e.URL = "http://api.github.com/x.zip" },
		"a URL of another host":  func(e *Extension) { e.URL = "https://evil.example/x.zip" },
		"a URL with a user":      func(e *Extension) { e.URL = "https://u:p@github.com/x.zip" },
		"a URL with a port":      func(e *Extension) { e.URL = "https://github.com:8443/x.zip" },
		"a host that only ends like one": func(e *Extension) {
			e.URL = "https://notgithub.com/x.zip"
		},
		"a package name with a capital": func(e *Extension) { e.PIE = "PhpRedis/phpredis" },
		"a package name with no vendor": func(e *Extension) { e.PIE = "phpredis" },
		"a version that runs a command": func(e *Extension) { e.Version = "6.3.0;id" },
		"a PECL field on a PIE source":  func(e *Extension) { e.SHA256 = testSum },
		"a path on a PIE source":        func(e *Extension) { e.Path = "ext" },
		"an option of no kind":          func(e *Extension) { e.Options = []string{"--prefix=/tmp"} },
		"an option that is not one":     func(e *Extension) { e.Options = []string{"enable-redis"} },
		"a value with a space":          func(e *Extension) { e.Options = []string{"--with-libzstd=/usr /tmp"} },
		"a value with a quote":          func(e *Extension) { e.Options = []string{`--with-libzstd="x"`} },
		"a value with a dollar":         func(e *Extension) { e.Options = []string{"--with-libzstd=$(id)"} },
		"a value with a backquote":      func(e *Extension) { e.Options = []string{"--with-libzstd=`id`"} },
		"a value with a newline":        func(e *Extension) { e.Options = []string{"--with-libzstd=a\nb"} },
		"a value for --disable":         func(e *Extension) { e.Options = []string{"--disable-redis-json=yes"} },
		"a feature set twice":           func(e *Extension) { e.Options = []string{"--enable-redis-lz4", "--disable-redis-lz4"} },
		"the configure of PHP":          func(e *Extension) { e.Options = []string{"--with-php-config=/x"} },
	}
	for name, change := range tests {
		e := pieEntry()
		change(&e)
		err := e.Check()
		if name == "the configure of PHP" {
			// Its form is an option's: CheckDeclared refuses it, as the
			// extension does not declare it.
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

func TestCheckRefusesOtherSources(t *testing.T) {
	for name, e := range map[string]Extension{
		"PECL with no hash":         {Name: "apcu", PECL: "apcu-5.1.28"},
		"PECL with a short hash":    {Name: "apcu", PECL: "apcu-5.1.28", SHA256: testSum[:63]},
		"PECL with no version":      {Name: "apcu", PECL: "apcu", SHA256: testSum},
		"PECL with a path":          {Name: "apcu", PECL: "apcu-5.1.28/../x", SHA256: testSum},
		"PECL and PIE at once":      {Name: "apcu", PECL: "apcu-5.1.28", SHA256: testSum, PIE: "apcu/apcu"},
		"a path above the app":      {Name: "x", Path: "../x"},
		"an absolute path":          {Name: "x", Path: "/etc"},
		"a path with a dot part":    {Name: "x", Path: "ext/./x"},
		"a path with a backslash":   {Name: "x", Path: `ext\x`},
		"a path of the app itself":  {Name: "x", Path: "."},
		"PHP's own with a hash":     {Name: "soap", SHA256: testSum},
		"PHP's own with a commit":   {Name: "soap", Commit: testCommit},
		"a path with a space":       {Name: "x", Path: "ext/my ext"},
		"a name of 65 characters":   {Name: "a" + strings.Repeat("b", 64)},
		"a name that begins with _": {Name: "_x"},
	} {
		if err := e.Check(); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

func TestCheckAllRefusesANameTwice(t *testing.T) {
	err := CheckAll([]Extension{{Name: "shmop"}, {Name: "SHMOP"}})
	if err == nil || !strings.Contains(err.Error(), "twice") {
		t.Fatalf("got %v", err)
	}
	if err := CheckAll([]Extension{{Name: "shmop"}, {Name: "soap"}}); err != nil {
		t.Fatal(err)
	}
}

func TestCheckPECLTakesANameOrNameVersion(t *testing.T) {
	for _, s := range []string{"apcu", "apcu-5.1.28", "igbinary-3.2.17RC1", "pecl_http"} {
		if err := CheckPECL(s); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	for _, s := range []string{"", "-apcu", "apcu-", "apcu-5.1", "apcu-latest", "apcu 5.1.28", "apcu-5.1.28/../x", "apcu;id", "--force"} {
		if CheckPECL(s) == nil {
			t.Errorf("%q taken", s)
		}
	}
}
