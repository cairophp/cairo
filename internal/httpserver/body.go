package httpserver

import (
	"errors"
	"io"
	"math"
	"net/http"
	"sync/atomic"
	"time"
)

// bodyStep is the first buffer of a body: it then doubles as it fills, so
// a client makes Cairo reserve at most twice what it has sent, or bodyStep,
// whatever length it declared.
const bodyStep = 64 << 10

// chunkedStep is the first buffer of a body that came without its length
// (chunked): nothing says how much will come, and most such bodies are
// small. With bodyStep there, a JSON POST of 270 bytes allocated 64 KiB and
// measured a third slower, and each client that sent its head and then
// waited held 64 KiB of the budget. It doubles as it fills, as any body's
// buffer does, so the rule of bodyStep holds from here: a jump to bodyStep
// had a client that sent 8 KiB and a byte hold 64, and served a body of
// 12 KB 5% slower than before, for 3% at 50 KB (cairophp/benchmarks,
// IMPROVEMENTS.md, step 44).
const chunkedStep = 8 << 10

// bodyWait is how long a body may take to arrive on a server that declared
// no read timeout: without one, a client that sends its head and then
// nothing held a goroutine, a connection and a buffer for as long as it
// liked.
const bodyWait = 60 * time.Second

// defaultBodies is the budget of a server that declares none (bodies).
const defaultBodies = 256 << 20

var (
	errBodyTooLarge = errors.New("request body too large")
	errBodiesFull   = errors.New("too many request bodies in flight")
)

// bodies is how many bytes of request bodies one server holds for PHP at
// once, in memory and as uploaded files: each request takes what it reads
// and gives it back once PHP is done with it. A request that would pass max is
// refused (503), so what clients send in parallel cannot grow the process
// or fill the disk without bound.
type bodies struct {
	max  int64
	held atomic.Int64
}

func (b *bodies) take(n int64) bool {
	if b.held.Add(n) > b.max {
		b.held.Add(-n)
		return false
	}
	return true
}

func (b *bodies) give(n int64) { b.held.Add(-n) }

// release gives back what the request's body held: its bytes of the
// server's budget, and the files of its form, which stand in for the body
// they came in and count until they are removed. A body that PHP read in
// pieces ends here: PHP has answered, and the handler in Go still runs.
func (ev *event) release() {
	if !ev.kept {
		ev.giveBack()
	}
	if ev.upload != nil {
		ev.upload.end()
	}
}

func (ev *event) giveBack() {
	if ev.held > 0 {
		ev.holds.give(ev.held)
		ev.held = 0
	}
	if ev.form != nil {
		ev.form.cleanup()
	}
}

// Keep has the files of the form stay for a request that PHP goes on with
// after its client left or its deadline passed, as PHP-FPM's stay until the
// script ends (wire.KeptEvent). The events of cached routes have none, and
// can be another goroutine's here.
func (ev *event) Keep() (done func()) {
	if ev.held == 0 && ev.form == nil {
		return func() {}
	}
	ev.kept = true
	return ev.giveBack
}

// intake is how one server reads what a request brings for PHP: the body
// and a form's fields and files, within PHP's own limits (Inputs).
type intake struct {
	Inputs
	bodies  bodies
	wait    time.Duration // for a body to arrive; 0: the server's read timeout bounds it
	uploads uploadDir

	stopping stopping // whether the server is
}

func newIntake(in Inputs, maxBodies int64, readTimeout float64) *intake {
	t := &intake{Inputs: in, uploads: uploadDir{parent: in.UploadTmpDir}}
	if t.bodies.max = maxBodies; maxBodies <= 0 {
		t.bodies.max = defaultBodies
	}
	if readTimeout <= 0 {
		t.wait = bodyWait
	}
	return t
}

// readBody reads the request's body for PHP, PostMaxSize at most, and
// returns it with how many bytes it took from the budget, which the caller
// gives back.
func (t *intake) readBody(w http.ResponseWriter, req *http.Request) (body []byte, held int64, err error) {
	n := req.ContentLength
	limit := t.PostMaxSize
	if limit <= 0 {
		limit = math.MaxInt64 // PHP's 0: no limit but the budget
	}
	switch {
	case n == 0:
		return nil, 0, nil
	case n > limit:
		return nil, 0, errBodyTooLarge
	}
	if t.wait > 0 {
		rc := http.NewResponseController(w)
		if rc.SetReadDeadline(time.Now().Add(t.wait)) == nil {
			// Not left for the handler: net/http reads on to learn that
			// the client left, and a deadline there ends the request. A
			// body that failed keeps it, so that net/http does not wait
			// for the rest of that body before it answers.
			defer func() {
				if err == nil {
					_ = rc.SetReadDeadline(time.Time{})
				}
			}()
		}
	}
	var r io.Reader = req.Body
	size := int64(bodyStep)
	if n < 0 { // chunked: the length is not known
		r = http.MaxBytesReader(w, req.Body, limit)
		size = chunkedStep
	} else {
		size = min(n, size)
	}
	defer func() {
		if err != nil {
			t.bodies.give(held)
			body, held = nil, 0
		}
	}()
	if !t.bodies.take(size) {
		return nil, 0, errBodiesFull
	}
	held = size
	buf := make([]byte, size)
	for read := 0; ; {
		m, err := io.ReadFull(r, buf[read:])
		read += m
		switch {
		case n >= 0 && int64(read) == n:
			return buf, held, nil
		case n < 0 && (err == io.EOF || err == io.ErrUnexpectedEOF):
			return buf[:read], held, nil
		case err != nil:
			return nil, held, err // the client sent less than it declared, too much, or went away
		}
		var next []byte // of a body without a length: its byte past the full buffer
		if n < 0 {
			if next, err = more(r); err != nil {
				return nil, held, err
			} else if next == nil {
				return buf, held, nil
			}
		}
		size = 2 * int64(len(buf))
		if n >= 0 {
			size = min(n, size)
		}
		if !t.bodies.take(size - held) {
			return nil, held, errBodiesFull
		}
		held = size
		grown := make([]byte, size)
		copy(grown, buf)
		read += copy(grown[read:], next)
		buf = grown
	}
}

// more reads one byte, or nothing from a reader that has ended. A body
// without a length is asked for it before its full buffer grows: nothing
// says that it goes on, and one that ended there took twice its size from
// the budget, and a new buffer, for a read that found nothing.
func more(r io.Reader) ([]byte, error) {
	next := make([]byte, 1)
	switch _, err := io.ReadFull(r, next); err {
	case nil:
		return next, nil
	case io.EOF:
		return nil, nil
	default:
		return nil, err
	}
}

// refuse answers a request whose body could not be read.
func refuse(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, errBodiesFull):
		w.Header().Set("Retry-After", "1")
		http.Error(w, "server busy", http.StatusServiceUnavailable)
	case errors.Is(err, errBodyTooLarge) || errors.As(err, &tooLarge):
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
	default:
		http.Error(w, "request body not received", http.StatusBadRequest)
	}
}
