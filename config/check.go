package config

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	versionRE = regexp.MustCompile(`^v?\d+\.\d+(\.\d+)?(-[0-9A-Za-z.]+)?$`)
	phpRE     = regexp.MustCompile(`^8\.\d+(\.\d+)?$`)
	iniKeyRE  = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,128}$`)
)

// resolve makes the file's relative paths relative to dir, the file's own
// directory, wherever the process was started from.
func (f *File) resolve(dir string) {
	abs := func(p *string) {
		if *p != "" && !filepath.IsAbs(*p) {
			*p = filepath.Join(dir, *p)
		}
	}
	abs(&f.App.Entry)
	abs(&f.PHPIni)
	for i := range f.HTTP {
		h := &f.HTTP[i]
		abs(&h.PublicDir)
		for prefix, d := range h.Static {
			abs(&d)
			h.Static[prefix] = d
		}
		if h.TLS != nil {
			abs(&h.TLS.Cert)
			abs(&h.TLS.Key)
		}
		if h.AutoTLS != nil {
			abs(&h.AutoTLS.Cache)
		}
	}
	for i := range f.GRPC {
		if t := f.GRPC[i].TLS; t != nil {
			abs(&t.Cert)
			abs(&t.Key)
		}
	}
	if s := f.Admin.Socket; s != nil {
		switch {
		case Off(s.Value):
			*s = Switch{} // as false: no admin API, not a socket of that name
		case s.Value == "" || s.Value == "auto":
		default:
			abs(&s.Value)
		}
	}
	if !filepath.IsAbs(f.Build.Rust) && f.Build.Rust != "" {
		abs(&f.Build.Rust)
	}
}

// at is a mistake in the setting at key.
func (f *File) at(key, format string, args ...any) error {
	return &settingError{line: f.lines[key], path: key, msg: fmt.Sprintf(format, args...)}
}

func (f *File) check() error {
	for _, step := range []func() error{f.checkVersions, f.checkApp, f.checkINI, f.checkLimits, f.checkShared, f.checkExtensions, f.checkServers, f.checkTracing, f.checkBuild} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

func (f *File) checkVersions() error {
	if f.Cairo != "" && !versionRE.MatchString(f.Cairo) {
		return f.at("cairo", "want a version such as \"0.17\" or \"0.17.1\", got %q", f.Cairo)
	}
	if f.PHP != "" && !phpRE.MatchString(f.PHP) {
		return f.at("php", "want a PHP version such as \"8.4\", got %q", f.PHP)
	}
	return nil
}

func (f *File) checkApp() error {
	switch f.App.Framework {
	case "", "none", "laravel", "symfony":
	default:
		return f.at("app.framework", "want none, laravel or symfony, got %q", f.App.Framework)
	}
	switch f.App.Mode {
	case "", "fibers", "isolated", "classic":
	default:
		return f.at("app.mode", "want fibers, isolated or classic, got %q", f.App.Mode)
	}
	return nil
}

// checkINI refuses what would not be one php.ini line: the entries are
// written as such, after the file's.
func (f *File) checkINI() error {
	for key, value := range f.INI {
		at := "ini." + key
		if !iniKeyRE.MatchString(key) {
			return f.at(at, "not a php.ini setting's name")
		}
		if strings.ContainsAny(value, "\n\r\x00") {
			return f.at(at, "a value of one line")
		}
		if key == "max_execution_time" || key == "max_input_time" {
			return f.at(at, "Cairo sets it itself: a request's deadline is Middleware::timeout(), or --timeout for a folder")
		}
	}
	return nil
}

func (f *File) checkLimits() error {
	l := f.Limits
	for key, n := range map[string]*int{"limits.max_in_flight": l.MaxInFlight, "limits.max_running": l.MaxRunning, "limits.max_requests": l.MaxRequests} {
		if n != nil && *n < 0 {
			return f.at(key, "want 0 (none) or more")
		}
	}
	for key, d := range map[string]*Duration{"limits.max_queue_wait": l.MaxQueueWait, "limits.newest_first_after": l.NewestFirstAfter} {
		if d != nil && d.Seconds() > 86400 {
			return f.at(key, "a day at most")
		}
	}
	if s := l.TimeSlice; s != nil && *s != 0 && (s.Seconds() < 0.001 || s.Seconds() > 60) {
		return f.at("limits.time_slice", "want 0, or 1ms to 60s")
	}
	return nil
}

// checkShared holds the limits to what the engine takes (setSharedLimits in
// internal/core/shared.go).
func (f *File) checkShared() error {
	s := f.Shared
	switch {
	case s == nil:
	case s.Names != nil && (*s.Names < 1 || *s.Names > 1<<16):
		return f.at("shared.names", "want 1 to 65536")
	case s.Value != nil && (*s.Value < 1<<10 || *s.Value > 1<<30):
		return f.at("shared.value", "want 1K to 1G")
	case s.Memory != nil && *s.Memory < 1<<20:
		return f.at("shared.memory", "want 1M or more")
	}
	return nil
}

func (f *File) checkServers() error {
	for i, h := range f.HTTP {
		at := "http[" + strconv.Itoa(i) + "]"
		if h.Listen == "" {
			return f.at(at, "name the address to listen on: listen: \":8080\"")
		}
		if h.TLS != nil && h.AutoTLS != nil {
			return f.at(at+".auto_tls", "a server has tls or auto_tls, not both")
		}
		if err := f.checkTLS(at+".tls", h.TLS); err != nil {
			return err
		}
		if a := h.AutoTLS; a != nil && (len(a.Domains) == 0 || a.Cache == "") {
			return f.at(at+".auto_tls", "name the domains and the cache directory")
		}
		if c := h.Compress; c != nil {
			for _, e := range c.Encodings {
				if e != "zstd" && e != "gzip" && e != "br" {
					return f.at(at+".compress.encodings", "want zstd, gzip or br, got %q", e)
				}
			}
		}
		if h.MaxBodies != nil && *h.MaxBodies <= 0 {
			return f.at(at+".max_bodies", "want a size above 0")
		}
	}
	for i, g := range f.GRPC {
		at := "grpc[" + strconv.Itoa(i) + "]"
		if g.Listen == "" {
			return f.at(at, "name the address to listen on: listen: \":50051\"")
		}
		if err := f.checkTLS(at+".tls", g.TLS); err != nil {
			return err
		}
	}
	return nil
}

func (f *File) checkTLS(at string, t *TLS) error {
	if t != nil && (t.Cert == "" || t.Key == "") {
		return f.at(at, "name the certificate's file (cert) and its key's (key)")
	}
	return nil
}

func (f *File) checkTracing() error {
	if t := f.Tracing; t != nil && t.Sample != nil && !(*t.Sample >= 0 && *t.Sample <= 1) { // also what is no number
		return f.at("tracing.sample", "want a share between 0 and 1")
	}
	return nil
}
