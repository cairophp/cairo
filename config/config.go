// Package config reads cairo.yml, the file that configures a Cairo app: the
// versions of Cairo and PHP it runs on, PHP's settings, the PHP threads, the
// limits and the servers. The runtime (cairo-runtime serve) and the CLI
// (cairo) both read it with this package, so the two cannot disagree on what
// a file says.
//
// A file is strict: a key that is not a setting, a key set twice or a value
// of the wrong type is an error that names the line and the key. Values may
// name the environment (${NAME}, ${NAME:-default}), and a relative path is
// relative to the file's directory.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"

	"go.yaml.in/yaml/v3"
)

// Name is the file's only name: Cairo looks for no other.
const Name = "cairo.yml"

// maxSize bounds what is read: a configuration is a page, not a megabyte.
const maxSize = 1 << 20

// File is a cairo.yml, read and checked.
type File struct {
	// Path is the file's absolute path.
	Path string `yaml:"-"`

	Cairo          string            `yaml:"cairo"` // the Cairo version the app runs on: "0.17" or "0.17.1"
	PHP            string            `yaml:"php"`   // the PHP version: "8.6"
	App            App               `yaml:"app"`
	PHPIni         string            `yaml:"php_ini"` // a php.ini file; none: Cairo's defaults alone
	INI            map[string]string `yaml:"ini"`     // php.ini settings, applied after php_ini
	Threads        *Count            `yaml:"threads"`
	OffloadThreads *Count            `yaml:"offload_threads"`
	Limits         Limits            `yaml:"limits"`
	Shared         *Shared           `yaml:"shared"`
	Hooks          *Hooks            `yaml:"hooks"`        // false: none; or a hook's name: false
	NonBlocking    []NonBlocking     `yaml:"non_blocking"` // extensions whose waits suspend only their fiber
	Blocking       []string          `yaml:"blocking"`     // extensions whose waits block the thread, as under PHP
	HTTP           []HTTP            `yaml:"http"`
	GRPC           []GRPC            `yaml:"grpc"`
	Diagnostics    Diagnostics       `yaml:"diagnostics"`
	Tracing        *Tracing          `yaml:"tracing"`
	Admin          Admin             `yaml:"admin"`
	Build          Build             `yaml:"build"` // read by the CLI only

	lines   map[string]int
	fromEnv map[string]bool // the keys whose value is the environment's
}

// App is what the app is and how its requests run.
type App struct {
	Entry     string `yaml:"entry"`     // the file cairo serve runs: server.php, public/index.php
	Framework string `yaml:"framework"` // none, laravel or symfony
	Mode      string `yaml:"mode"`      // fibers, isolated or classic
}

// Limits are App's limits, and how a stop waits.
type Limits struct {
	MaxInFlight      *int      `yaml:"max_in_flight"`
	MaxRunning       *int      `yaml:"max_running"`
	MaxQueueWait     *Duration `yaml:"max_queue_wait"`
	NewestFirstAfter *Duration `yaml:"newest_first_after"`
	MaxRequests      *int      `yaml:"max_requests"`
	MaxMemory        *Size     `yaml:"max_memory"`
	MaxTotalMemory   *Size     `yaml:"max_total_memory"` // of all PHP threads: requests wait past it
	TimeSlice        *Duration `yaml:"time_slice"`
	Grace            *Duration `yaml:"grace"` // for the requests in flight at a stop
	Drain            *Duration `yaml:"drain"` // serving on after a stop signal, not ready
}

// Shared is App::sharedLimits(): the bounds of what the PHP threads share
// by a name (Cairo\Sync\Atomic, Cairo\Sync\Map). A missing one is Cairo's
// default.
type Shared struct {
	Names  *int  `yaml:"names"`  // names of one kind
	Value  *Size `yaml:"value"`  // bytes of one value, with its key
	Memory *Size `yaml:"memory"` // bytes of all values
}

// HTTP is an HTTP server. Its routes are server.php's.
type HTTP struct {
	Listen       string            `yaml:"listen"`
	PublicDir    string            `yaml:"public_dir"`
	Static       map[string]string `yaml:"static"` // URL prefix => directory
	Compress     *Compress         `yaml:"compress"`
	MaxBodies    *Size             `yaml:"max_bodies"`
	Timeouts     *Timeouts         `yaml:"timeouts"`
	Metrics      *Switch           `yaml:"metrics"` // true: /metrics
	Health       *Health           `yaml:"health"`
	TLS          *TLS              `yaml:"tls"`
	AutoTLS      *AutoTLS          `yaml:"auto_tls"`
	RedirectHTTP *Switch           `yaml:"redirect_http"` // true: :80
}

// Compress is what $http->compress() takes.
type Compress struct {
	Encodings []string `yaml:"encodings"` // zstd, gzip, br; none: zstd and gzip
	MinBytes  *Size    `yaml:"min_bytes"`
	Types     []string `yaml:"types"`
	// SkipPrivate: a signed-in client's private answers leave uncompressed.
	SkipPrivate bool `yaml:"skip_private"`
}

// Timeouts are a server's; a missing one is Cairo's default.
type Timeouts struct {
	Read   *Duration `yaml:"read"`
	Write  *Duration `yaml:"write"`
	Header *Duration `yaml:"header"`
	Idle   *Duration `yaml:"idle"`
}

// Health is the paths of the liveness and readiness endpoints.
type Health struct {
	Live  string `yaml:"live"`
	Ready string `yaml:"ready"`
}

// TLS is a certificate and its key, from two files.
type TLS struct {
	Cert string `yaml:"cert"`
	Key  string `yaml:"key"`
}

// AutoTLS is certificates from an ACME authority (Let's Encrypt).
type AutoTLS struct {
	Domains   []string `yaml:"domains"`
	Cache     string   `yaml:"cache"`
	Email     string   `yaml:"email"`
	Directory string   `yaml:"directory"`
}

// GRPC is a gRPC server. Its services are server.php's.
type GRPC struct {
	Listen string `yaml:"listen"`
	TLS    *TLS   `yaml:"tls"`
}

// Diagnostics are the detectors.
type Diagnostics struct {
	SlowRequests   *Duration `yaml:"slow_requests"`
	HeavyRoutes    *Duration `yaml:"heavy_routes"`
	DetectBlocking *Duration `yaml:"detect_blocking"`
	DetectLeaks    *bool     `yaml:"detect_leaks"`
	DetectRaces    *bool     `yaml:"detect_races"`
}

// Tracing is OpenTelemetry's traces.
type Tracing struct {
	Service  string   `yaml:"service"`
	Endpoint string   `yaml:"endpoint"`
	Sample   *float64 `yaml:"sample"`
}

// Admin is the runtime's admin API, on a Unix socket.
type Admin struct {
	Socket *Switch `yaml:"socket"` // true or auto: Cairo's place for it; false, off, no or 0 (any case, Off): none
}

// Load reads and checks the file at path, with the process's environment.
func Load(path string) (*File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Read(f)
}

// Read reads and checks the open file f, with the process's environment: a
// caller that checked what it opened parses those bytes and no others.
func Read(f *os.File) (*File, error) {
	abs, err := filepath.Abs(f.Name())
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSize {
		return nil, fmt.Errorf("%s: larger than %d bytes", abs, maxSize)
	}
	return Parse(abs, data, os.LookupEnv)
}

// Parse checks data as the file at path (absolute), with lookup for the
// environment.
func Parse(path string, data []byte, lookup func(string) (string, bool)) (*File, error) {
	file := &File{Path: path}
	if err := file.parse(data, lookup); err != nil {
		return nil, fmt.Errorf("%s:%w", path, err)
	}
	return file, nil
}

func (f *File) parse(data []byte, lookup func(string) (string, bool)) error {
	doc, err := document(data)
	if err != nil {
		return err
	}
	from := map[*yaml.Node]string{}
	if err := expand(doc, lookup, from); err != nil {
		return err
	}
	d := decoder{lines: map[string]int{}, from: from, fromEnv: map[string]bool{}, budget: maxValues}
	if err := d.decode(doc.Content[0], reflect.ValueOf(f).Elem(), ""); err != nil {
		return err
	}
	f.lines, f.fromEnv = d.lines, d.fromEnv
	f.resolve(filepath.Dir(f.Path))
	return f.check()
}

// document is the one document of the file. What follows a second "---" would
// be settings that nobody reads.
func document(data []byte) (*yaml.Node, error) {
	in := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := in.Decode(&doc); err != nil && err != io.EOF {
		return nil, fmt.Errorf(" %w", err)
	}
	if len(doc.Content) == 0 {
		return nil, errors.New(" empty: write at least the line cairo: \"x.y\"")
	}
	for {
		var more yaml.Node
		switch err := in.Decode(&more); {
		case err == io.EOF:
			return &doc, nil
		case err != nil:
			return nil, fmt.Errorf(" %w", err)
		case len(more.Content) > 0 && !isNull(more.Content[0]):
			return nil, fmt.Errorf("%d: a second document: write all settings in one, with no --- between them", more.Content[0].Line)
		}
	}
}

// Line is the line that sets key ("limits.max_requests", "http[0].listen"),
// or 0 where the file does not set it.
func (f *File) Line(key string) int {
	return f.lines[key]
}

// Find looks for the file in dir and in the directories above it, as git
// looks for .git, and returns its path, or "" where there is none.
func Find(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		path := filepath.Join(dir, Name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", nil
		}
		dir = parent
	}
}
