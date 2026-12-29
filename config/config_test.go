package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func env(vars map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
}

const full = `cairo: "0.17"
php: 8.10
app:
  entry: public/index.php
  framework: laravel
  mode: fibers
php_ini: php.ini
ini:
  memory_limit: 256M
  error_reporting: E_ALL & ~E_DEPRECATED
threads: ${THREADS:-auto}
offload_threads: 2
limits:
  max_requests: 500
  max_memory: 128M
  max_queue_wait: 5s
  time_slice: 0
  grace: 30s
http:
  - listen: ":${PORT}"
    public_dir: public
    static:
      /assets: public/build
    compress: true
    timeouts:
      read: 30s
    metrics: true
    health:
      ready: /ready
    redirect_http: true
grpc:
  - listen: ":50051"
    tls: {cert: /etc/tls/cert.pem, key: key.pem}
diagnostics:
  slow_requests: 1s
  detect_leaks: true
  detect_races: true
tracing:
  service: shop
  sample: 0.1
admin:
  socket: auto
build:
  extensions: [intl, gmp]
  pecl: [redis, apcu-5.1.28]
  pie:
    - package: phpredis/phpredis
      version: ^6.3
      options: [--enable-redis-zstd]
  folders:
    - path: ext/billing
  apk: [zstd-dev, zstd-static]
  go: [example.com/geo@v1.2.3]
`

func TestParseFull(t *testing.T) {
	f, err := Parse("/app/cairo.yml", []byte(full), env(map[string]string{"PORT": "8080"}))
	if err != nil {
		t.Fatal(err)
	}
	checks := []struct{ name, got, want string }{
		{"php", f.PHP, "8.10"},
		{"entry", f.App.Entry, "/app/public/index.php"},
		{"php_ini", f.PHPIni, "/app/php.ini"},
		{"listen", f.HTTP[0].Listen, ":8080"},
		{"public_dir", f.HTTP[0].PublicDir, "/app/public"},
		{"static", f.HTTP[0].Static["/assets"], "/app/public/build"},
		{"grpc cert", f.GRPC[0].TLS.Cert, "/etc/tls/cert.pem"},
		{"grpc key", f.GRPC[0].TLS.Key, "/app/key.pem"},
		{"ini", f.INILines(), "error_reporting=E_ALL & ~E_DEPRECATED\nmemory_limit=256M\n"},
		{"pie", f.Build.PIE[0].Package + " " + f.Build.PIE[0].Version + " " + f.Build.PIE[0].Options[0], "phpredis/phpredis ^6.3 --enable-redis-zstd"},
		{"folder", f.Build.Folders[0].Path, "ext/billing"}, // as cairo.lock has it
		{"apk", strings.Join(f.Build.APK, " "), "zstd-dev zstd-static"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, c.got, c.want)
		}
	}
	if !f.Threads.Auto() || *f.OffloadThreads != 2 {
		t.Errorf("threads %v, offload %v", *f.Threads, *f.OffloadThreads)
	}
	if *f.Limits.MaxMemory != 128<<20 || time.Duration(*f.Limits.MaxQueueWait) != 5*time.Second || *f.Limits.TimeSlice != 0 {
		t.Errorf("limits %+v", f.Limits)
	}
	if f.HTTP[0].Compress == nil || !f.HTTP[0].Metrics.On || f.HTTP[0].Metrics.Value != "" {
		t.Errorf("http %+v", f.HTTP[0])
	}
	if f.Line("limits.max_memory") != 15 || f.Line("http[0].compress") != 24 {
		t.Errorf("lines: max_memory %d, compress %d", f.Line("limits.max_memory"), f.Line("http[0].compress"))
	}
}

func TestDeclaration(t *testing.T) {
	f, err := Parse("/app/cairo.yml", []byte(full), env(map[string]string{"PORT": "8080", "THREADS": "4"}))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(f.Declaration())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`["threads",[4],"/app/cairo.yml:11 (threads)"]`,
		`["concurrency",["fibers"],"/app/cairo.yml:6 (app.mode)"]`,
		`["maxMemory",[134217728],`,
		`["timeSlice",[0],`,
		`["detectLeaks",[true],`,
		`["detectRaces",[true],`,
		`["tracing",["shop",null,0.1],`,
		`"listen":":8080"`,
		`["static",["/assets","/app/public/build"],"/app/cairo.yml:23 (http[0].static./assets)"]`,
		`["compress",[[],1024,[]],`,
		`["timeouts",[30,0,10,120],`,
		`["metrics",["/metrics"],`,
		`["health",["/healthz","/ready"],`,
		`["redirectHttp",[":80"],`,
		`["tls",["/etc/tls/cert.pem","/app/key.pem"],"/app/cairo.yml:33 (grpc[0].tls)"]`,
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("declaration lacks %s\n%s", want, data)
		}
	}
}

// shared: is one call of App::sharedLimits(), with null for what the file
// leaves to Cairo.
func TestDeclarationOfSharedLimits(t *testing.T) {
	f, err := Parse("/app/cairo.yml", []byte("shared:\n  names: 4096\n  memory: 256M\n"), env(nil))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(f.Declaration())
	if want := `["sharedLimits",[4096,null,268435456],"/app/cairo.yml:1 (shared)"]`; !strings.Contains(string(data), want) {
		t.Errorf("the declaration lacks %s:\n%s", want, data)
	}
}

func TestDeclarationOfTheThreadsThatRun(t *testing.T) {
	f, err := Parse("/app/cairo.yml", []byte("app:\n  mode: isolated\nthreads: 64\nlimits:\n  max_running: 4\n"), env(nil))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(f.Declaration())
	if want := `["maxRunning",[4],"/app/cairo.yml:5 (limits.max_running)"]`; err != nil || !strings.Contains(string(data), want) {
		t.Errorf("declaration lacks %s (%v)\n%s", want, err, data)
	}
}

func TestMistakes(t *testing.T) {
	cases := []struct{ name, yml, want string }{
		{"unknown key", "cairo: \"0.17\"\nthreds: 4\n", ":2: threds: no such setting (the file has admin, app, blocking, build,"},
		{"unknown nested", "limits:\n  max_reqs: 5\n", ":2: limits.max_reqs: no such setting (limits has drain, grace,"},
		{"twice", "threads: 2\nthreads: 3\n", ":2: threads: set twice"},
		{"type", "limits:\n  max_requests: lots\n", ":2: limits.max_requests: want a whole number, got \"lots\""},
		{"count", "threads: 0\n", `:1: threads: want "auto" or a number above 0, got "0"`},
		{"running", "limits:\n  max_running: -1\n", ":2: limits.max_running: want 0 (none) or more"},
		{"duration", "limits:\n  grace: 30\n", ":2: limits.grace: want a time with its unit"},
		{"size", "limits:\n  max_memory: 12X\n", ":2: limits.max_memory: want a size such as 8M"},
		{"shared names", "shared:\n  names: 0\n", ":2: shared.names: want 1 to 65536"},
		{"shared value", "shared:\n  value: 2G\n", ":2: shared.value: want 1K to 1G"},
		{"shared memory", "shared:\n  memory: 4K\n", ":2: shared.memory: want 1M or more"},
		{"shared key", "shared:\n  maps: 4\n", ":2: shared.maps: no such setting"},
		{"mode", "app:\n  mode: threads\n", ":2: app.mode: want fibers, isolated or classic"},
		{"listen", "http:\n  - public_dir: public\n", ":2: http[0]: name the address to listen on"},
		{"section", "http:\n  - listen: \":80\"\n    compress: yes\n", ":3: http[0].compress: want true, false or the section's settings"},
		{"env", "http:\n  - listen: ${NOPE}\n", ":2: the environment has no NOPE"},
		{"ini line", "ini:\n  a b: 1\n", ":2: ini.a b: not a php.ini setting's name"},
		{"list", "build:\n  pecl: redis\n", ":2: build.pecl: want a list"},
		{"extension", "build:\n  extensions: [soap, pdo-pgsql]\n", `:2: build.extensions[1]: "pdo-pgsql" is not an extension's name`},
		{"pecl", "build:\n  pecl: [apcu-latest]\n", `:2: build.pecl[0]: "apcu-latest" is not a PECL package`},
		{"pie package", "build:\n  pie:\n    - package: PhpRedis\n", `:3: build.pie[0].package: "PhpRedis" is not a package of Packagist`},
		{"pie no package", "build:\n  pie:\n    - version: ^6.3\n", ":3: build.pie[0]: name its package"},
		{"pie version", "build:\n  pie:\n    - package: phpredis/phpredis\n      version: 6.3;id\n", ":4: build.pie[0].version: want a version or a constraint"},
		{"pie option", "build:\n  pie:\n    - package: phpredis/phpredis\n      options: [\"--with-zstd=a b\"]\n", ":4: build.pie[0].options: option"},
		{"pie key", "build:\n  pie:\n    - package: phpredis/phpredis\n      commit: abc\n", ":4: build.pie[0].commit: no such setting"},
		{"folder above", "build:\n  folders:\n    - path: ../ext\n", `:3: build.folders[0].path: "../ext" is not a folder inside the app's`},
		{"folder absolute", "build:\n  folders:\n    - path: /etc\n", `:3: build.folders[0].path: "/etc" is not a folder`},
		{"apk option", "build:\n  apk: [--allow-untrusted]\n", `:2: build.apk[0]: "--allow-untrusted" is not an Alpine package's name`},
		{"apk version", "build:\n  apk: [zstd-dev=1.5.6-r0]\n", `:2: build.apk[0]: "zstd-dev=1.5.6-r0" is not an Alpine package's name`},
		{"go", "build:\n  go: [\"a;b\"]\n", ":2: build.go[0]: want module@version or a directory"},
		{"too many", "build:\n  extensions: [" + strings.Repeat("a, ", 64) + "a]\n", ":1: build: 65 extensions: a build takes 64 at most"},
		{"both tls", "http:\n  - listen: \":443\"\n    tls: {cert: a, key: b}\n    auto_tls: {domains: [x.test], cache: c}\n", ":4: http[0].auto_tls: a server has tls or auto_tls, not both"},
		{"sample", "tracing:\n  sample: 1.5\n", ":2: tracing.sample: want a share between 0 and 1"},
		{"sample no number", "tracing:\n  sample: nan\n", ":2: tracing.sample: want a share between 0 and 1"},
		{"second document", "threads: 2\n---\nmax_threads: 3\n", ":3: a second document"},
		{"third document", "threads: 2\n---\n---\nthreads: 3\n", ":4: a second document"},
		{"broken second document", "threads: 2\n---\na: [\n", "yaml:"},
		{"empty", "", "empty"},
		{"yaml", "a: [", "yaml:"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse("/app/cairo.yml", []byte(c.yml), env(nil))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
			if !strings.HasPrefix(err.Error(), "/app/cairo.yml:") {
				t.Errorf("%v does not name the file", err)
			}
		})
	}
}

// The markers of the one document are no second one.
func TestDocumentMarkers(t *testing.T) {
	for _, yml := range []string{"---\nthreads: 2\n", "threads: 2\n...\n", "threads: 2\n---\n", "---\nthreads: 2\n---\n# nothing\n"} {
		if f, err := Parse("/app/cairo.yml", []byte(yml), env(nil)); err != nil || f.Threads == nil || *f.Threads != 2 {
			t.Errorf("%q: %v", yml, err)
		}
	}
}

func TestExpand(t *testing.T) {
	vars := env(map[string]string{"A": "a", "EMPTY": ""})
	cases := []struct{ in, want string }{
		{"${A}", "a"},
		{"x${A}y${A}", "xaya"},
		{"${B:-b}", "b"},
		{"${EMPTY:-d}", "d"},
		{"${B:-${A}}/x", "a/x"},
		{"${B:-${C:-${A}:80}}", "a:80"},
		{"${A:-${NOPE}}", "a"},
		{"${B:-$$5}", "$5"},
		{"${B:-$${A}}", "${A}"},
		{"${B:-{}}", "{}"},
		{"${EMPTY}", ""},
		{"$$A", "$A"},
		{"cost $5", "cost $5"},
		{"end$", "end$"},
	}
	for _, c := range cases {
		got, err := expandString(c.in, vars)
		if err != nil || got != c.want {
			t.Errorf("%q: got %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{"${A", "${1A}", "${}", "${B}", "${B:-${A}", "${B:-${C}}"} {
		if _, err := expandString(bad, vars); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
	_, err := Parse("/c.yml", []byte("php: ${NL}\n"), env(map[string]string{"NL": "8.4\nx"}))
	if err == nil || !strings.Contains(err.Error(), "line break") {
		t.Errorf("a line break from the environment: %v", err)
	}
}

func TestSwitchesAndSections(t *testing.T) {
	f, err := Parse("/c.yml", []byte("http:\n  - listen: \":80\"\n    metrics: /m\n    compress: false\n    health:\n    redirect_http: false\nadmin:\n  socket: false\n"), env(nil))
	if err != nil {
		t.Fatal(err)
	}
	h := f.HTTP[0]
	if h.Metrics.Value != "/m" || h.Compress != nil || h.Health == nil || h.RedirectHTTP.On || f.Admin.Socket.On {
		t.Errorf("%+v %+v", h, f.Admin)
	}
}

// admin.socket: off and no are false, as the words say: no admin API, and
// no socket of that name in the app's folder.
func TestAdminSocketOffWords(t *testing.T) {
	// Each as YAML has it, bare and quoted: what YAML 1.1 would make a bool or a number too.
	for _, word := range []string{"false", "False", "FALSE", "off", "Off", "OFF", "no", "No", "NO", "0", `"off"`, `"0"`, `'No'`} {
		f, err := Parse("/app/cairo.yml", []byte("admin:\n  socket: "+word+"\n"), env(nil))
		if err != nil {
			t.Fatal(err)
		}
		if s := f.Admin.Socket; s == nil || s.On || s.Value != "" {
			t.Errorf("socket: %s gives %+v, want off", word, s)
		}
	}
	f, err := Parse("/app/cairo.yml", []byte("admin:\n  socket: run/admin.sock\n"), env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if s := f.Admin.Socket; s == nil || !s.On || s.Value != "/app/run/admin.sock" {
		t.Errorf("socket: run/admin.sock gives %+v", s)
	}
}

func TestSizes(t *testing.T) {
	for in, want := range map[string]int64{"0": 0, "512": 512, "8K": 8 << 10, "8M": 8 << 20, "1G": 1 << 30, "2mb": 2 << 20} {
		got, err := parseSize(in)
		if err != nil || got != want {
			t.Errorf("%s: got %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "-1", "1T", "M", "1.5M", "99999999999G"} {
		if _, err := parseSize(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

func TestFindAndLoad(t *testing.T) {
	root := t.TempDir()
	deep := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := Find(deep); err != nil || got != "" {
		t.Fatalf("no file: got %q, %v", got, err)
	}
	path := filepath.Join(root, Name)
	if err := os.WriteFile(path, []byte("cairo: \"0.17\"\napp:\n  entry: server.php\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Find(deep)
	if err != nil || got != path {
		t.Fatalf("got %q, %v; want %q", got, err, path)
	}
	f, err := Load(got)
	if err != nil {
		t.Fatal(err)
	}
	if f.App.Entry != filepath.Join(root, "server.php") {
		t.Errorf("entry %q", f.App.Entry)
	}
	big := filepath.Join(root, "big.yml")
	if err := os.WriteFile(big, make([]byte, maxSize+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(big); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("a file past the limit: %v", err)
	}
}

// compress: skip_private: true is the last argument of compress(); without
// it the call is as before.
func TestCompressSkipPrivate(t *testing.T) {
	f, err := Parse("/c.yml", []byte("http:\n  - listen: \":80\"\n    compress:\n      skip_private: true\n"), env(nil))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(f.Declaration())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `["compress",[[],1024,[],[],true],`) {
		t.Errorf("declaration: %s", data)
	}
}
