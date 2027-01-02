// Package httpserver serves the HTTP servers declared in server.php. Go does
// the listening, routing, timeouts and static files; only matched routes reach
// PHP.
package httpserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/cairophp/cairo/internal/middleware"
	"github.com/cairophp/cairo/internal/servertls"
	"github.com/cairophp/cairo/internal/telemetry"
	"github.com/cairophp/cairo/internal/wire"
)

// Dispatcher sends a call to PHP and returns PHP's answer: its status and
// headers, as bytes that nobody writes to again (response.decode), and the
// response body. A large body is lent, not copied: lent is then not nil
// (response.keep, response.free, response.own).
type Dispatcher interface {
	DispatchLent(ctx context.Context, ev wire.Event) (meta, body []byte, lent wire.Lent, err error)
}

var paramRe = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)(\.\.\.)?\}`)

// Server is one HTTP listener, and with $http->redirectHttp() the plain
// one beside it.
type Server struct {
	srv      *http.Server
	ln       net.Listener
	redirect *redirect
	log      *slog.Logger
	intake   *intake
}

// New builds one declared HTTP server and opens its listener. With tel, its
// requests are traced and measured, as declared.
func New(decl Declaration, php Dispatcher, log *slog.Logger, tel *telemetry.Telemetry) (*Server, error) {
	in := newIntake(decl.Inputs, decl.MaxBodies, decl.ReadTimeout)
	handler, err := decl.handler(php, log, tel, in)
	if err != nil {
		return nil, err
	}
	srv := &http.Server{
		Handler:      handler,
		ReadTimeout:  wire.Seconds(decl.ReadTimeout),
		WriteTimeout: wire.Seconds(decl.WriteTimeout),
		// A client that sends its head slowly, or keeps a connection open
		// with nothing to ask, holds a file descriptor (slowloris).
		ReadHeaderTimeout: wire.Seconds(decl.HeaderTimeout),
		IdleTimeout:       wire.Seconds(decl.IdleTimeout),
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	srv.RegisterOnShutdown(in.stopping.begin)
	var secure *servertls.TLS
	if decl.TLS != nil {
		if secure, err = servertls.New(*decl.TLS, log); err != nil {
			return nil, err
		}
		srv.TLSConfig = secure.Config
	}
	if decl.H2C {
		srv.Protocols = new(http.Protocols)
		srv.Protocols.SetHTTP1(true)
		srv.Protocols.SetUnencryptedHTTP2(true)
	}
	s := &Server{srv: srv, log: log, intake: in}
	if s.ln, err = net.Listen("tcp", decl.Listen); err != nil {
		return nil, err
	}
	if decl.TLS == nil {
		s.ln, srv.ConnContext = lentListener{s.ln}, withLentConn
	}
	if decl.RedirectHTTP != "" {
		if s.redirect, err = newRedirect(decl.RedirectHTTP, s.ln.Addr(), secure, srv.ErrorLog); err != nil {
			s.ln.Close()
			return nil, err
		}
		log.Info("http redirect listening", "addr", s.redirect.ln.Addr().String(), "to", s.Addr())
	}
	return s, nil
}

// handler builds the server's router with what is around it: the files Go
// serves, the measuring and the declared middleware.
func (decl *Declaration) handler(php Dispatcher, log *slog.Logger, tel *telemetry.Telemetry, in *intake) (http.Handler, error) {
	mux := http.NewServeMux()
	if err := decl.handleOps(mux, tel); err != nil {
		return nil, err
	}
	cache := newResponseCache(cacheMaxBytes)
	srv := served{stall: stallOf(decl.WriteTimeout), paced: decl.WriteTimeout <= 0, intake: in}
	comp, err := newCompressor(decl.Compress, srv.pace())
	if err != nil {
		return nil, err
	}
	srv.comp = comp
	var untimed func(*http.Request) bool
	noTimeout := map[string]bool{}
	for _, r := range decl.Routes {
		pattern := r.Method + " " + r.Path
		if r.Method == "*" {
			pattern = r.Path // $http->fallback(): any method
		}
		var h http.Handler
		if r.native != nil {
			h = nativeHandler(r, srv.intake, log)
		} else {
			h = routeHandler(r, php, cache, log, srv)
		}
		if r.Scripts {
			s, err := openScripts(decl.Scripts, decl.ScriptsFront)
			if err != nil {
				return nil, err
			}
			h = s.handler(h)
		}
		mux.Handle(pattern, h)
		if r.NoTimeout {
			noTimeout[pattern] = true
		}
	}
	if len(noTimeout) > 0 {
		// The timeout runs before the route is known, so it asks.
		untimed = func(req *http.Request) bool {
			_, pattern := mux.Handler(req)
			return noTimeout[pattern]
		}
	}
	for _, s := range decl.Static {
		prefix := "/" + strings.Trim(s.Prefix, "/") + "/"
		files, err := staticFiles(prefix, s.Dir)
		if err != nil {
			return nil, err
		}
		mux.Handle("GET "+prefix, files)
	}
	var routes http.Handler = mux
	if len(decl.Sendfile) > 0 {
		files, err := openSentFiles(decl.Sendfile, log)
		if err != nil {
			return nil, err
		}
		routes = files.handler(mux)
	}
	if decl.PublicDir != "" {
		var err error
		if routes, err = publicFiles(decl.PublicDir, routes); err != nil {
			return nil, err
		}
	}
	routes = tel.HTTP(comp.handler(routes), decl.isOps)
	handler, err := middleware.HTTP(routes, decl.Middleware, log, untimed)
	if err != nil {
		return nil, err
	}
	return refuseControls(handler), nil
}

// Addr is the address the server listens on.
func (s *Server) Addr() string { return s.ln.Addr().String() }

// Serve blocks until the server stops.
func (s *Server) Serve() error {
	errs := make(chan error, 2) // room for both, so neither goroutine outlives its listener
	serving := 1
	go func() { errs <- s.serve() }()
	if s.redirect != nil {
		serving++
		go func() { errs <- s.redirect.serve() }()
	}
	for ; serving > 0; serving-- {
		if err := <-errs; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	return nil
}

func (s *Server) serve() error {
	if s.srv.TLSConfig != nil {
		return s.srv.ServeTLS(s.ln, "", "") // the certificate is the config's
	}
	return s.srv.Serve(s.ln)
}

// Shutdown stops accepting connections and waits for in-flight requests.
func (s *Server) Shutdown(ctx context.Context) error {
	if s.redirect != nil {
		_ = s.redirect.srv.Shutdown(ctx) // its requests are answered at once
	}
	return s.srv.Shutdown(ctx)
}

// event is a request as PHP receives it (Cairo\Http\Request). It is also
// the context of its call: the request's own, with the client that PHP may
// answer in pieces (stream.go).
type event struct {
	context.Context
	w      http.ResponseWriter
	mu     sync.Mutex    // holds the handler back while an operation of PHP writes (writerOf)
	ended  bool          // the handler is returning: w is not to be used
	began  began         // what PHP made of the client instead of answering: a stream, a WebSocket
	req    *http.Request // what a WebSocket's handshake reads (websocket.go)
	stall  time.Duration // how long one write may take: the server's write timeout, or defaultStall
	upload *bodyStream   // the request's body, when PHP reads it in pieces (bodystream.go)
	stops  *stopping     // whether the server is stopping (stopping.go)

	route   int
	name    string // "GET /users/{id}", for logs
	method  string
	path    string
	rawPath string // as the client wrote it, when that is not path (target.go)
	query   string
	headers http.Header
	params  map[string]string
	body    []byte
	remote  string
	host    string
	proto   string
	tls     bool
	port    int // of the listener the request came in on; 0 for a Unix socket
	values  map[string]any
	form    *multipartForm
	script  *script // the script of a request to $http->scripts() (scripts.go)
	holds   *bodies // what the body's bytes are counted in, held of them
	held    int64
	kept    bool // PHP reads on after the handler has returned (Keep)
}

// RouteName is the route's method and pattern, for the slow request log.
func (ev *event) RouteName() string { return ev.name }

// AppendWire encodes the request for PHP; the body goes as raw bytes.
func (ev *event) AppendWire(b []byte, id int64, deadline int64) []byte {
	n := 13
	if deadline > 0 {
		n++
	}
	if len(ev.values) > 0 {
		n++
	}
	if ev.form != nil {
		n += 2
	}
	if ev.script != nil {
		n++
	}
	if ev.rawPath != "" {
		n++
	}
	if ev.port > 0 {
		n++
	}
	b = wire.AppendMap(b, n)
	b = wire.AppendString(wire.AppendKey(b, "type"), "http")
	b = wire.AppendInt(wire.AppendKey(b, "id"), id)
	if deadline > 0 {
		b = wire.AppendInt(wire.AppendKey(b, "deadline"), deadline)
	}
	b = wire.AppendInt(wire.AppendKey(b, "route"), int64(ev.route))
	b = wire.AppendString(wire.AppendKey(b, "method"), ev.method)
	b = wire.AppendString(wire.AppendKey(b, "path"), ev.path)
	if ev.rawPath != "" {
		b = wire.AppendString(wire.AppendKey(b, "raw_path"), ev.rawPath)
	}
	b = wire.AppendString(wire.AppendKey(b, "query"), ev.query)
	b = wire.BeginPacked(wire.AppendKey(b, "head"))
	b = wire.EndPacked(appendHeaders(b, ev.headers), len(b))
	b = wire.AppendValue(wire.AppendKey(b, "params"), ev.params)
	b = wire.AppendString(wire.AppendKey(b, "remote"), ev.remote)
	b = wire.AppendString(wire.AppendKey(b, "host"), ev.host)
	b = wire.AppendString(wire.AppendKey(b, "proto"), ev.proto)
	b = wire.AppendBool(wire.AppendKey(b, "tls"), ev.tls)
	if ev.port > 0 {
		b = wire.AppendInt(wire.AppendKey(b, "port"), int64(ev.port))
	}
	if len(ev.values) > 0 {
		b = wire.AppendValue(wire.AppendKey(b, "values"), ev.values)
	}
	if sc := ev.script; sc != nil {
		b = wire.AppendMap(wire.AppendKey(b, "script"), 5)
		b = wire.AppendString(wire.AppendKey(b, "file"), sc.file)
		b = wire.AppendString(wire.AppendKey(b, "name"), sc.name)
		b = wire.AppendString(wire.AppendKey(b, "path_info"), sc.pathInfo)
		b = wire.AppendString(wire.AppendKey(b, "root"), sc.dir)
		b = wire.AppendString(wire.AppendKey(b, "port"), sc.port)
	}
	if ev.form != nil {
		b = wire.AppendList(wire.AppendKey(b, "form"), len(ev.form.fields))
		for _, f := range ev.form.fields {
			b = wire.AppendString(wire.AppendString(wire.AppendList(b, 2), f[0]), f[1])
		}
		b = wire.AppendList(wire.AppendKey(b, "files"), len(ev.form.files))
		for _, f := range ev.form.files {
			b = wire.AppendMap(b, 7)
			b = wire.AppendString(wire.AppendKey(b, "field"), f.Field)
			b = wire.AppendString(wire.AppendKey(b, "name"), f.Name)
			b = wire.AppendString(wire.AppendKey(b, "full_path"), f.FullPath)
			b = wire.AppendString(wire.AppendKey(b, "type"), f.Type)
			b = wire.AppendInt(wire.AppendKey(b, "size"), f.Size)
			b = wire.AppendString(wire.AppendKey(b, "tmp_name"), f.TmpName)
			b = wire.AppendInt(wire.AppendKey(b, "error"), int64(f.Error))
		}
	}
	// The body is last and not in b: Tail.
	return wire.AppendTail(wire.AppendKey(b, "body"), len(ev.body))
}

// Tail is the request's body, which the engine copies behind the event
// (wire.TailEvent).
func (ev *event) Tail() []byte { return ev.body }

// served is what the routes of one server have in common.
type served struct {
	stall  time.Duration // how long one write to a client may take (event.stall)
	paced  bool          // no write timeout: a large answer is written piece by piece, each in stall
	intake *intake
	comp   *compressor // nil unless the server compresses its answers
}

// pace is the time each piece of a large answer has; 0 where the server's
// write timeout bounds the answer.
func (s served) pace() time.Duration {
	if s.paced {
		return s.stall
	}
	return 0
}

// paramNames are the names of a route's path parameters, and those of them
// that are one segment ({name}, where {name...} is the rest of the path).
func paramNames(path string) (names, single []string) {
	for _, m := range paramRe.FindAllStringSubmatch(path, -1) {
		names = append(names, m[1])
		if m[2] == "" {
			single = append(single, m[1])
		}
	}
	return names, single
}

func routeHandler(r Route, php Dispatcher, cache *responseCache, log *slog.Logger, srv served) http.Handler {
	if srv.intake == nil {
		srv.intake = newIntake(defaultInputs, 0, 0)
	}
	names, single := paramNames(r.Path)
	name := r.Method + " " + r.Path
	pace := srv.pace()
	var policy *cachePolicy
	if r.Cache != nil {
		policy = newCachePolicy(r.ID, *r.Cache)
		policy.name, policy.log = name, log
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if leavesItsPlace(req, names, single) {
			http.NotFound(w, req)
			return
		}
		// The cache first: a request it answers needs no event, because PHP
		// does not see it. A request with a body never uses the cache: PHP
		// reads the body, which is no part of the key, so the answer to one
		// client's body would be served to all.
		key, cached := policy.key(req)
		cached = cached && req.ContentLength == 0
		var stale *response // served while this request's call rebuilds it
		if cached {
			resp, refresh := cache.lookup(key, policy, req.Method == http.MethodGet)
			if resp != nil && !refresh {
				srv.comp.writeKept(w, req, resp, cache, key, pace)
				return
			}
			stale = resp
			// PHP may answer HEAD without a body, so HEAD only reads what a
			// GET stored and never fills the cache.
			cached = req.Method == http.MethodGet
		}
		ev := srv.intake.newEvent(w, req, r, names)
		if ev == nil {
			return // not a request of the cache's: those have no body to refuse
		}
		ev.name, ev.stall, ev.stops = name, srv.stall, &srv.intake.stopping
		defer ev.release()
		if !cached {
			resp, err := callPHP(ev, php, ev)
			// PHP has answered: what the request held is free for the next
			// one, however long this client takes to read its answer.
			ev.release()
			if st := ev.end(&resp); st != nil {
				resp.free()
				st.finish(err != nil || resp.status >= http.StatusInternalServerError)
				return
			}
			if err == nil {
				err = resp.decode(w.Header())
			}
			if err != nil {
				resp.free()
				writeError(w, req, err, log)
				return
			}
			defer resp.free()
			srv.comp.write(w, req, &resp, pace)
			return
		}
		call := func(ctx context.Context) (*response, error) {
			r, err := callPHP(ctx, php, ev)
			if err == nil {
				r.header = http.Header{}
				err = r.decode(r.header)
			}
			r.own() // the cache and the requests that share the answer keep it
			srv.comp.keep(&r, policy)
			return &r, err
		}
		if stale != nil {
			cache.refresh(req.Context(), key, policy, call)
			srv.comp.writeKept(w, req, stale, cache, key, pace)
			return
		}
		resp, err := cache.fetch(req.Context(), key, policy, call)
		if err != nil {
			writeError(w, req, err, log)
			return
		}
		srv.comp.writeKept(w, req, resp, cache, key, pace)
	})
}

// isMultipart reports whether the request's body is a form with parts,
// which PHP receives as fields and files.
func isMultipart(h http.Header) bool {
	const prefix = "multipart/form-data"
	ct := h.Get("Content-Type")
	return len(ct) >= len(prefix) && strings.EqualFold(ct[:len(prefix)], prefix)
}

// newEvent reads req into the event PHP receives. It answers the client
// itself and returns nil when the request is refused. The event holds the
// body's share of the budget and the form's files until its release.
func (t *intake) newEvent(w http.ResponseWriter, req *http.Request, route Route, names []string) *event {
	if route.StreamBody {
		ev := &event{upload: openBody(w, req)}
		ev.fill(w, req, route.ID, pathParams(req, names))
		return ev
	}
	body, held, err := t.readBody(w, req)
	if err != nil {
		refuse(w, err)
		return nil
	}
	ev := &event{body: body, holds: &t.bodies, held: held}
	if !route.RawBody && isMultipart(req.Header) {
		ev.form, err = t.parseMultipart(body, req.Header.Get("Content-Type"))
		if err != nil {
			ev.release()
			http.Error(w, "malformed multipart body", http.StatusBadRequest)
			return nil
		}
		ev.body = nil // like PHP, php://input is empty for multipart/form-data
	}
	ev.fill(w, req, route.ID, pathParams(req, names))
	return ev
}

// pathParams are the values of the route's parameters in req's path.
func pathParams(req *http.Request, names []string) map[string]string {
	if len(names) == 0 {
		return nil // crosses as an empty array, as a route without parameters has
	}
	params := make(map[string]string, len(names))
	for _, n := range names {
		params[n] = req.PathValue(n)
	}
	return params
}

// fill sets what an event has of its request apart from the body.
func (ev *event) fill(w http.ResponseWriter, req *http.Request, route int, params map[string]string) {
	ev.Context, ev.w, ev.req = req.Context(), w, req
	ev.route, ev.params = route, params
	ev.method, ev.path, ev.query = req.Method, req.URL.Path, req.URL.RawQuery
	ev.rawPath = rawPath(req)
	ev.headers, ev.host, ev.proto = req.Header, req.Host, req.Proto
	ev.remote, ev.tls = req.RemoteAddr, req.TLS != nil
	if a, ok := req.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok {
		ev.port = a.Port
	}
	ev.values = middleware.Values(req.Context())
	ev.script, _ = req.Context().Value(scriptKey{}).(*script)
}

// response is PHP's answer to one request. With lent, its body is not its
// own (Dispatcher): the request gives it back when it has written it, what
// may wait for the client keeps it first, and what outlives the request
// takes a copy.
//
// Its headers are in header only where the response is kept: those of an
// answer to one request go from fields straight to that request's (decode).
type response struct {
	status int
	fields []byte // the headers as PHP sent them, in memory that nobody writes to again
	header http.Header
	body   []byte
	lent   wire.Lent
	packed *packed // the body compressed, for a response that is kept (compress_cache.go)
}

// free ends the use of a lent body.
func (r *response) free() {
	if r.lent != nil {
		r.lent.Release()
		r.body, r.lent = nil, nil
	}
}

// keep has the body in memory that can be held while a client is waited for.
func (r *response) keep() {
	if r.lent != nil {
		r.body = r.lent.Keep(0)
	}
}

// own makes the body the response's own, so that it can be kept.
func (r *response) own() {
	if r.lent != nil {
		body := bytes.Clone(r.body)
		r.free()
		r.body = body
	}
}

var errBadResponse = errors.New("bad php response")

// callPHP returns a value, not a pointer: uncached routes then allocate
// nothing for it. Its headers are still to be decoded.
func callPHP(ctx context.Context, php Dispatcher, ev *event) (response, error) {
	raw, body, lent, err := php.DispatchLent(ctx, ev)
	if err != nil {
		return response{}, err
	}
	status, fields, err := decodeStatus(raw)
	if err != nil {
		if lent != nil {
			lent.Release()
		}
		return response{}, fmt.Errorf("%w: %w", errBadResponse, err)
	}
	if status == 0 {
		status = http.StatusOK
	}
	return response{status: status, fields: fields, body: body, lent: lent}, nil
}

// decode adds the response's headers to h, whose strings are then parts of
// fields: that memory is this answer's alone (Dispatcher). The headers of an
// answer that is malformed are none, and what was in h goes with them.
func (r *response) decode(h http.Header) error {
	if err := decodeFields(unsafe.String(unsafe.SliceData(r.fields), len(r.fields)), h); err != nil {
		clear(h)
		return fmt.Errorf("%w: %w", errBadResponse, err)
	}
	return nil
}

// write sends the response, whose headers are in w's already where they were
// decoded there. Its own header may be the cache's, so the map is never
// handed over; a value slice is, because decodeFields left it no room to be
// appended to in place. req is nil where w does not write the body to
// the request's connection as it is.
func (r *response) write(w http.ResponseWriter, req *http.Request, pace time.Duration) {
	r.head(w.Header())
	var conn *lentConn
	if req != nil && r.lent != nil && len(r.body) >= lentMin {
		conn = lentConnOf(req)
	}
	if conn != nil {
		conn.lend(r, pace)
		defer conn.settle()
		pace = 0 // conn's
	} else {
		r.keep()
	}
	w.WriteHeader(r.status)
	_, _ = writePaced(w, w, r.body, pace)
}

func (r *response) head(h http.Header) {
	for k, vs := range r.header {
		if old, ok := h[k]; ok {
			h[k] = append(old, vs...)
			continue
		}
		h[k] = vs
	}
}
