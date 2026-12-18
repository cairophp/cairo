package httpserver

import (
	"io"
	"net/http"
	"strconv"
	"time"
)

// wholeMax is the largest body that is compressed in one piece, into a
// buffer: a larger one is compressed as it is written.
const wholeMax = 4 << 20

// handler compresses the answers of next. It is around everything that
// answers (the routes, the files of static(), publicDir() and sendfile()),
// because each of them writes to the writer it was given. The request goes
// on as it came, not as a copy: the router names the route on it, which the
// handlers before this one read when it is back.
func (c *compressor) handler(next http.Handler) http.Handler {
	if c == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !transformable(req) {
			next.ServeHTTP(w, req)
			return
		}
		q := parseAccept(req.Header["Accept-Encoding"])
		restoreETags(req.Header, q)
		cw := &compressWriter{ResponseWriter: w, c: c, enc: q.pick(c.each), head: req.Method == http.MethodHead, signedIn: c.signedIn(req)}
		clean := false
		defer func() { cw.finish(clean) }()
		next.ServeHTTP(cw, req)
		clean = true
	})
}

// compressWriter decides, when an answer's head is known, whether its body
// leaves compressed. The head is held back until then: until the first
// byte, the first flush, or the end.
type compressWriter struct {
	http.ResponseWriter
	c      *compressor
	enc    encoding // what the client takes of the server's, or encNone
	status int      // held back; 0 once it is sent, or when none was set
	begun  bool     // the head is sent
	head   bool     // a HEAD request: the head of the answer, and no body
	// signedIn: the request has a cookie or credentials, where the server
	// leaves such a client's private answers as they are (SkipPrivate).
	signedIn bool
	stream   streamEncoder // the body goes through it
}

// Unwrap is for http.ResponseController: deadlines and what else this
// writer does not change.
func (w *compressWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *compressWriter) WriteHeader(status int) {
	if w.begun {
		w.ResponseWriter.WriteHeader(status) // net/http says what is wrong with it
		return
	}
	if status >= 100 && status < 200 {
		w.ResponseWriter.WriteHeader(status) // 103 Early Hints: not the answer
		return
	}
	w.status = status
}

// begin sends the head. first is what the body begins with, nil when none
// is known yet (a flush, the end); it reports whether first is the whole
// body, which the caller then sends compressed in one piece.
func (w *compressWriter) begin(first []byte) (whole bool) {
	w.begun = true
	status := w.status
	if status == 0 {
		status = http.StatusOK
	}
	h := w.Header()
	// As net/http would, were the body not encoded: only where the handler
	// set no Content-Type. One it set to nil asks for no type at all.
	if _, typed := h["Content-Type"]; !typed && len(first) > 0 && len(h["Content-Encoding"]) == 0 {
		h["Content-Type"] = []string{http.DetectContentType(first)}
	}
	if status == http.StatusNotModified {
		vary(h) // a 304 has the head of its 200
	}
	if !w.c.encodable(status, h) || w.signedIn && private(h) {
		w.ResponseWriter.WriteHeader(status)
		return false
	}
	vary(h)
	length := -1
	if cl := h["Content-Length"]; len(cl) == 1 {
		if n, err := strconv.Atoi(cl[0]); err == nil && n >= 0 {
			length = n
		}
	}
	// Without a length, a first piece is all there is to judge by, and no
	// piece at all (a flush) is a stream.
	size := length
	if size < 0 && first != nil {
		size = len(first)
	}
	if w.enc == encNone || size >= 0 && size < w.c.minBytes {
		w.ResponseWriter.WriteHeader(status)
		return false
	}
	if first != nil && length == len(first) && length <= wholeMax && !w.head {
		return true
	}
	if !w.head && !w.c.takeStream() {
		w.ResponseWriter.WriteHeader(status) // as many streams as the server holds encoders for
		return false
	}
	encode(h, w.enc, -1)
	w.ResponseWriter.WriteHeader(status)
	if !w.head {
		w.stream = w.c.enc.open(w.enc, w.ResponseWriter)
	}
	return false
}

func (w *compressWriter) Write(p []byte) (int, error) {
	if !w.begun {
		if len(p) == 0 {
			return 0, nil // no body yet
		}
		if w.begin(p) {
			return w.writeWhole(p)
		}
	}
	if w.stream != nil {
		return writePaced(w.stream, w.ResponseWriter, p, w.c.pace)
	}
	return writePaced(w.ResponseWriter, w.ResponseWriter, p, w.c.pace)
}

// writeWhole sends p, the whole body, compressed, with its length; or as it
// is when that is not shorter.
func (w *compressWriter) writeWhole(p []byte) (int, error) {
	status := w.status
	if status == 0 {
		status = http.StatusOK
	}
	buf := w.c.enc.buffer()
	defer w.c.enc.release(buf)
	*buf = w.c.enc.encodeAll(w.enc, *buf, p)
	if len(*buf) >= len(p) {
		w.ResponseWriter.WriteHeader(status)
		return writePaced(w.ResponseWriter, w.ResponseWriter, p, w.c.pace)
	}
	encode(w.Header(), w.enc, len(*buf))
	w.ResponseWriter.WriteHeader(status)
	if _, err := writePaced(w.ResponseWriter, w.ResponseWriter, *buf, w.c.pace); err != nil {
		return 0, err
	}
	return len(p), nil
}

// ReadFrom keeps a file that is sent as it is on the kernel's way to the
// socket (http.ServeContent), which only the server's own writer knows. A
// file that leaves compressed holds an open encoder until it has left, so
// on a server with no write timeout each of its pieces has the time of one
// write, as a piece of a large answer has (writeBody): a client that stops
// reading is cut, and does not hold the encoder for good.
func (w *compressWriter) ReadFrom(r io.Reader) (int64, error) {
	if !w.begun {
		w.begin(nil)
	}
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok && w.stream == nil {
		return rf.ReadFrom(r)
	}
	if w.stream == nil || w.c.pace <= 0 {
		return io.Copy(struct{ io.Writer }{w}, r)
	}
	return io.Copy(&pacedPieces{w: w, rc: http.NewResponseController(w.ResponseWriter)}, r)
}

// pacedPieces is the writer of a file's pieces: io.Copy's, 32 KiB each.
type pacedPieces struct {
	w  *compressWriter
	rc *http.ResponseController
}

func (p *pacedPieces) Write(b []byte) (int, error) {
	_ = p.rc.SetWriteDeadline(time.Now().Add(p.w.c.pace)) // a writer without deadlines had none to pass
	return p.w.Write(b)
}

// FlushError is http.Flusher for http.ResponseController. A flush before
// any byte begins a stream: its head is sent, and what follows is
// compressed piece by piece, each flush ending one.
func (w *compressWriter) FlushError() error {
	if !w.begun {
		w.begin(nil)
	}
	if w.stream != nil {
		if err := w.stream.Flush(); err != nil {
			return err
		}
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *compressWriter) Flush() { _ = w.FlushError() }

// finish ends the answer when its handler has returned, or has panicked
// (clean is false: a stream that failed is cut, http.ErrAbortHandler).
func (w *compressWriter) finish(clean bool) {
	if !w.begun && clean && w.status != 0 {
		w.begin(nil) // a head with no body: a redirect, a 304
	}
	if w.stream != nil {
		_ = w.c.enc.close(w.enc, w.stream, clean) // the client has gone, if it fails
		w.stream = nil
		w.c.streams.Add(-1)
	}
}
