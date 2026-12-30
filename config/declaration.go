package config

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Declaration is what the runtime hands to PHP for Cairo\App to start from:
// for the app and for each server, the setters to call and their arguments,
// as server.php would call them, with where in the file each comes from. The
// setters check the values as they check server.php's, and a setter that
// server.php then calls as well fails with both places.
func (f *File) Declaration() map[string]any {
	http := make([]map[string]any, len(f.HTTP))
	for i, h := range f.HTTP {
		http[i] = map[string]any{"listen": h.Listen, "calls": f.httpCalls(i, h)}
	}
	grpc := make([]map[string]any, len(f.GRPC))
	for i, g := range f.GRPC {
		calls := [][]any{}
		if g.TLS != nil {
			at := "grpc[" + strconv.Itoa(i) + "].tls"
			calls = append(calls, f.call(at, "tls", g.TLS.Cert, g.TLS.Key))
		}
		grpc[i] = map[string]any{"listen": g.Listen, "calls": calls}
	}
	return map[string]any{"app": f.appCalls(), "http": http, "grpc": grpc}
}

// call is one setter: its name, its arguments and where the file sets it.
func (f *File) call(key, method string, args ...any) []any {
	where := f.Path + ":" + strconv.Itoa(f.lines[key]) + " (" + key + ")"
	return []any{method, args, where}
}

func (f *File) appCalls() [][]any {
	calls := [][]any{}
	add := func(key, method string, args ...any) { calls = append(calls, f.call(key, method, args...)) }
	if f.Threads != nil {
		add("threads", "threads", f.Threads.php())
	}
	if f.OffloadThreads != nil {
		add("offload_threads", "offloadThreads", f.OffloadThreads.php())
	}
	if f.App.Mode != "" {
		add("app.mode", "concurrency", f.App.Mode)
	}
	l := f.Limits
	if l.MaxInFlight != nil {
		add("limits.max_in_flight", "maxInFlight", *l.MaxInFlight)
	}
	if l.MaxRunning != nil {
		add("limits.max_running", "maxRunning", *l.MaxRunning)
	}
	if l.NewestFirstAfter != nil {
		add("limits.newest_first_after", "newestFirstAfter", l.NewestFirstAfter.Seconds())
	}
	if l.MaxQueueWait != nil {
		add("limits.max_queue_wait", "maxQueueWait", l.MaxQueueWait.Seconds())
	}
	if l.MaxRequests != nil {
		add("limits.max_requests", "maxRequests", *l.MaxRequests)
	}
	if l.MaxMemory != nil {
		add("limits.max_memory", "maxMemory", int64(*l.MaxMemory))
	}
	if l.MaxTotalMemory != nil {
		add("limits.max_total_memory", "maxTotalMemory", int64(*l.MaxTotalMemory))
	}
	if l.TimeSlice != nil {
		add("limits.time_slice", "timeSlice", l.TimeSlice.Seconds())
	}
	if s := f.Shared; s != nil {
		var names, value, memory any
		if s.Names != nil {
			names = *s.Names
		}
		if s.Value != nil {
			value = int64(*s.Value)
		}
		if s.Memory != nil {
			memory = int64(*s.Memory)
		}
		add("shared", "sharedLimits", names, value, memory)
	}
	calls = append(calls, f.extensionCalls()...)
	d := f.Diagnostics
	if d.SlowRequests != nil {
		add("diagnostics.slow_requests", "slowRequests", d.SlowRequests.Seconds())
	}
	if d.HeavyRoutes != nil {
		add("diagnostics.heavy_routes", "heavyRoutes", d.HeavyRoutes.Seconds())
	}
	if d.DetectBlocking != nil {
		add("diagnostics.detect_blocking", "detectBlocking", d.DetectBlocking.Seconds())
	}
	if d.DetectLeaks != nil {
		add("diagnostics.detect_leaks", "detectLeaks", *d.DetectLeaks)
	}
	if d.DetectRaces != nil {
		add("diagnostics.detect_races", "detectRaces", *d.DetectRaces)
	}
	if t := f.Tracing; t != nil {
		var sample any
		if t.Sample != nil {
			sample = *t.Sample
		}
		add("tracing", "tracing", nullable(t.Service), nullable(t.Endpoint), sample)
	}
	return calls
}

func (f *File) httpCalls(i int, h HTTP) [][]any {
	at := "http[" + strconv.Itoa(i) + "]"
	calls := [][]any{}
	add := func(key, method string, args ...any) { calls = append(calls, f.call(at+"."+key, method, args...)) }
	if h.PublicDir != "" {
		add("public_dir", "publicDir", h.PublicDir)
	}
	prefixes := make([]string, 0, len(h.Static))
	for p := range h.Static {
		prefixes = append(prefixes, p)
	}
	sort.Strings(prefixes)
	for _, p := range prefixes {
		add("static."+p, "static", p, h.Static[p])
	}
	if c := h.Compress; c != nil {
		minBytes := int64(1024)
		if c.MinBytes != nil {
			minBytes = int64(*c.MinBytes)
		}
		if c.SkipPrivate {
			add("compress", "compress", list(c.Encodings), minBytes, list(c.Types), []any{}, true)
		} else {
			add("compress", "compress", list(c.Encodings), minBytes, list(c.Types))
		}
	}
	if h.MaxBodies != nil {
		add("max_bodies", "maxBodies", int64(*h.MaxBodies))
	}
	if t := h.Timeouts; t != nil {
		add("timeouts", "timeouts", seconds(t.Read, 0), seconds(t.Write, 0), seconds(t.Header, 10), seconds(t.Idle, 120))
	}
	if m := h.Metrics; m != nil && m.On {
		add("metrics", "metrics", m.Or("/metrics"))
	}
	if hl := h.Health; hl != nil {
		add("health", "health", or(hl.Live, "/healthz"), or(hl.Ready, "/readyz"))
	}
	if t := h.TLS; t != nil {
		add("tls", "tls", t.Cert, t.Key)
	}
	if a := h.AutoTLS; a != nil {
		add("auto_tls", "autoTls", a.Domains, a.Cache, a.Email, a.Directory)
	}
	if r := h.RedirectHTTP; r != nil && r.On {
		add("redirect_http", "redirectHttp", r.Or(":80"))
	}
	return calls
}

// INILines is the file's ini settings as php.ini lines, in the order of their
// names, so the same file starts PHP the same way. A value is a quoted
// php.ini string, so a ; or a & of a password is a character and not a
// comment or an operator, and no value can end its line or begin another
// setting (checkINI refuses a line break). Only what php.ini must read
// unquoted stays bare: a number or a size, a boolean word, and an
// expression of the E_ constants (E_ALL & ~E_DEPRECATED); never a value
// from the environment.
func (f *File) INILines() string {
	keys := make([]string, 0, len(f.INI))
	for k := range f.INI {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		v := f.INI[k]
		b.WriteString(k)
		b.WriteByte('=')
		if !f.fromEnv["ini."+k] && iniBare(v) {
			b.WriteString(v)
		} else {
			b.WriteString(`"` + iniQuoted.Replace(v) + `"`)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

var (
	iniNumber     = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?[KMGkmg]?$`)
	iniBool       = regexp.MustCompile(`^(?i:on|off|true|false|yes|no|none|null)$`)
	iniExpression = regexp.MustCompile(`^[A-Z0-9_ &|^~!()]+$`)
	iniName       = regexp.MustCompile(`[A-Z_][A-Z0-9_]*`)
)

// iniBare says whether v is read as php.ini means it only when it is not
// quoted: a number or a size, a boolean word, or an expression whose every
// name is an E_ constant.
func iniBare(v string) bool {
	if iniNumber.MatchString(v) || iniBool.MatchString(v) {
		return true
	}
	if !iniExpression.MatchString(v) {
		return false
	}
	names := iniName.FindAllString(v, -1)
	for _, n := range names {
		if !strings.HasPrefix(n, "E_") {
			return false
		}
	}
	return len(names) > 0
}

func (c Count) php() any {
	if c.Auto() {
		return "auto"
	}
	return int(c)
}

func seconds(d *Duration, def float64) float64 {
	if d == nil {
		return def
	}
	return d.Seconds()
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// list is never nil: PHP's setters take an array, and JSON's null is none.
func list(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// iniQuoted writes a value as a double-quoted php.ini string, in which \, "
// and $ are escaped.
var iniQuoted = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`)
