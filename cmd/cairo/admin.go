package main

import (
	"flag"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/cairophp/cairo/admin"
	"github.com/cairophp/cairo/config"
	"github.com/cairophp/cairo/internal/adminserver"
	"github.com/cairophp/cairo/internal/core"
	"github.com/cairophp/cairo/internal/spec"
	"github.com/cairophp/cairo/internal/telemetry"
)

// adminSocket is where the admin API listens: what --admin-socket names
// ("auto", a path, or off, no, false or 0 in any case for none: config.Off), else what cairo.yml's admin.socket does, whose
// default is "auto"; without a cairo.yml, nowhere. "" is nowhere.
func (p project) adminSocket(flagged, entry string) string {
	choice := flagged
	if choice == "" && p.file != nil {
		choice = "auto"
		if s := p.file.Admin.Socket; s != nil {
			choice = map[bool]string{true: s.Or("auto"), false: "off"}[s.On]
		}
	}
	switch {
	case choice == "" || config.Off(choice):
		return ""
	case choice == "auto" || choice == "true":
		return admin.Socket(p.dir(entry))
	}
	path, err := filepath.Abs(choice)
	if err != nil {
		return choice
	}
	return path
}

// dir is the app's directory: cairo.yml's, or the served file's.
func (p project) dir(entry string) string {
	if p.file != nil {
		return filepath.Dir(p.file.Path)
	}
	if fi, err := os.Stat(entry); err == nil && fi.IsDir() {
		return appDir(entry)
	}
	return appDir(filepath.Dir(entry))
}

// running is what the admin API reports of the server and does to it.
type running struct {
	proj    project
	entry   string
	engine  *core.Engine
	tel     *telemetry.Telemetry
	decls   *declarations
	config  admin.Config
	started time.Time
	restart chan<- struct{} // what has the process start anew in place
	log     *slog.Logger
}

func (r *running) Info() admin.Info {
	info := admin.Info{
		Version: version, PHP: core.PHPVersion(), PID: os.Getpid(), Started: r.started,
		Dir: r.proj.dir(r.entry), Entry: r.entry, Mode: modeOf(r.engine.Spec()), Servers: []admin.Server{},
	}
	if r.proj.file != nil {
		info.Config = r.proj.file.Path
	}
	for _, h := range r.decls.http {
		info.Servers = append(info.Servers, admin.Server{Kind: "http", Listen: h.Listen})
	}
	for _, g := range r.decls.grpc {
		info.Servers = append(info.Servers, admin.Server{Kind: "grpc", Listen: g.Listen})
	}
	return info
}

func (r *running) Stats() admin.Stats {
	s := r.engine.Stats()
	return admin.Stats{
		Threads: s.Threads, Busy: s.Busy, OffloadThreads: s.OffloadThreads, InFlight: s.InFlight,
		Restarts: s.Restarts, Recycled: s.Recycled, Reloads: r.engine.Reloads(),
	}
}

func (r *running) Config() admin.Config { return r.config }

// Reload gives the server the code on disk: a program's needs a new process,
// which starts once this one's requests are answered.
func (r *running) Reload() error {
	if r.engine.HasMain() {
		ask(r.restart, r.log, "admin", newProgram)
		return nil
	}
	return reload(r.engine, r.log, "admin")
}

func (r *running) Drain() { r.tel.Drain() }

// Stop is a SIGTERM: the server stops as a signal stops it, with its drain,
// and a program that handles the signal itself gets it.
func (r *running) Stop() { _ = syscall.Kill(syscall.Getpid(), syscall.SIGTERM) }

// startAdmin serves the admin API, where the server has a socket for it. A
// socket that cannot be made is a warning: the server serves without one.
func startAdmin(path string, r *running, logs *adminserver.Logs) func() {
	if path == "" {
		return func() {}
	}
	s, err := adminserver.Listen(path, r, logs, r.log)
	if err != nil {
		r.log.Warn("no admin socket", "err", err)
		return func() {}
	}
	r.log.Info("admin socket", "path", path)
	return s.Close
}

// configOf is GET /v1/config: the file, the php.ini and the flags given.
func configOf(p project, iniPath string, noINI bool, flags map[string]string) admin.Config {
	c := admin.Config{PHPIni: iniPath, NoINI: noINI, Flags: flags}
	if p.file != nil {
		c.File = p.file.Path
		c.INI = p.file.INI
	}
	return c
}

// flagsGiven is the flags the command line gave, by name.
func flagsGiven(fs *flag.FlagSet) map[string]string {
	given := map[string]string{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = f.Value.String() })
	return given
}

func modeOf(s *spec.Spec) string {
	switch {
	case s.Classic:
		return "classic"
	case s.Isolated:
		return "isolated"
	}
	return "fibers"
}
