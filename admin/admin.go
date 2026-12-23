// Package admin is the runtime's admin API, version 1: what a running
// cairo-runtime serve answers on a Unix socket, for the CLI (cairo status,
// reload, logs, stop) and for whatever else runs as the same user. The
// socket is the only way in: its directory is the user's alone (0700), so
// the file system's permissions are the API's authentication, and it is
// never on a server's port.
//
// Version 1 only grows: a field or an endpoint may be added, none is
// removed or changes its meaning.
package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// Info is GET /v1/info: what runs.
type Info struct {
	Version string    `json:"version"` // the runtime's
	PHP     string    `json:"php"`     // PHP_VERSION
	PID     int       `json:"pid"`
	Started time.Time `json:"started"`
	Dir     string    `json:"dir"`              // the app's directory
	Config  string    `json:"config,omitempty"` // the cairo.yml it goes by
	Entry   string    `json:"entry"`            // the file it serves
	Mode    string    `json:"mode"`             // fibers, isolated or classic
	Servers []Server  `json:"servers"`
}

// Server is a server that listens.
type Server struct {
	Kind   string `json:"kind"` // http or grpc
	Listen string `json:"listen"`
}

// Stats is GET /v1/stats: the PHP threads at one moment.
type Stats struct {
	Threads        int   `json:"threads"`
	Busy           int   `json:"busy"` // request threads running PHP now
	OffloadThreads int   `json:"offload_threads"`
	InFlight       int64 `json:"in_flight"`
	Restarts       int64 `json:"restarts"` // threads started again after they died
	Recycled       int64 `json:"recycled"` // threads replaced at a limit of the app
	Reloads        int64 `json:"reloads"`
}

// Config is GET /v1/config: where the settings come from.
type Config struct {
	File   string            `json:"file,omitempty"`    // cairo.yml
	PHPIni string            `json:"php_ini,omitempty"` // the php.ini PHP was started with
	NoINI  bool              `json:"no_ini"`            // none at all
	INI    map[string]string `json:"ini,omitempty"`     // cairo.yml's ini settings
	Flags  map[string]string `json:"flags,omitempty"`   // the flags of cairo-runtime serve
}

// Answer is what POST /v1/reload, /v1/drain and /v1/stop answer.
type Answer struct {
	Done  bool   `json:"done"`
	Error string `json:"error,omitempty"`
}

// SocketDir is where the sockets of the apps that name no path are:
// $XDG_RUNTIME_DIR/cairo, which is the user's alone, or else a directory
// of the user's in the system's temporary directory.
func SocketDir() string {
	// Only this user's: root that sudo -E gave a user's XDG_RUNTIME_DIR
	// would put its socket in a directory that user can rename.
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" && ownDir(d) {
		return filepath.Join(d, "cairo")
	}
	return filepath.Join(os.TempDir(), "cairo-"+strconv.Itoa(os.Getuid()))
}

// Socket is the socket of the app in dir when it names no path: one per
// app, so the CLI finds it from the app's directory alone. The name is a
// hash, because a socket's path is short (108 bytes) and a directory's is
// not.
func Socket(dir string) string {
	// The same directory reached through a link (macOS's /tmp) is one app.
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	sum := sha256.Sum256([]byte(filepath.Clean(dir)))
	return filepath.Join(SocketDir(), hex.EncodeToString(sum[:8])+".sock")
}
