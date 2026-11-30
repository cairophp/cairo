package test

import (
	"testing"
)

// A stream that an extension hands to PHP (an ssh2 channel) is read with
// PHP's stream functions, which are not the extension's: what waits below
// is the extension's library, on the connection that one of the extension's
// functions made. Where the extension is listed with `concurrent: true`,
// that wait is the extension's too: five fibers that each read an answer
// that takes 0.3 s finish together, and the thread is free meanwhile.
func TestStreamOfAListedExtensionWaitsOnTheFiber(t *testing.T) {
	env := waitsExtension(t)
	s := serveOnOneThread(t, "testdata/waits-ext/server.php", append(env, "CAIRO_NB_LEVEL=concurrent")...)
	var got struct {
		Took    float64
		Answers []string
	}
	decode(t, s.whileWaiting(t, "/stream?n=5&after=0.3&addr="+pongAfter(t)), &got)
	if got.Took < 0.25 || got.Took > 0.8 {
		t.Errorf("5 fibers that each read an answer after 0.3s took %.2fs", got.Took)
	}
	if len(got.Answers) != 5 {
		t.Fatalf("answers: %v", got.Answers)
	}
	for i, answer := range got.Answers {
		if answer != "pong" {
			t.Errorf("fiber %d read %q", i, answer)
		}
	}
}
