package telemetry

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/propagation"
)

// arriving is n requests in one trace that their client chose, with the
// flag that asks for it to be recorded (01) or not (00).
func arriving(n int, flags string) []*http.Request {
	requests := make([]*http.Request, n)
	for i := range requests {
		r := httptest.NewRequest("GET", "/users/7", nil)
		r.Header.Set("Traceparent", "00-00000000000000000000000000000001-0000000000000001-"+flags)
		requests[i] = r
	}
	return requests
}

// Whether a trace that arrives is recorded is not the caller's to say:
// with no share every one is, and with a share about that share of them,
// whatever the trace id and the flag. The trace is continued either way.
func TestSamplingOfTracesThatArrive(t *testing.T) {
	t.Setenv("OTEL_TRACES_SAMPLER", "")
	for _, flags := range []string{"00", "01"} {
		rec, _ := traced(t, sampler(nil), arriving(1, flags)...)
		spans := rec.Ended()
		if len(spans) != 1 {
			t.Fatalf("no share, flags %s: %d spans recorded, want 1", flags, len(spans))
		}
		if id := spans[0].SpanContext().TraceID().String(); id != "00000000000000000000000000000001" {
			t.Errorf("no share, flags %s: the span is in trace %s, not the one that arrived", flags, id)
		}
	}

	share := 0.25
	const n = 2000
	for _, flags := range []string{"00", "01"} {
		rec, _ := traced(t, sampler(&share), arriving(n, flags)...)
		// A trace id of 1 is below every ratio's bound: by the id alone,
		// all of them would be recorded.
		if got := len(rec.Ended()); got < n/8 || got > n*3/8 {
			t.Errorf("share %.2f, flags %s: %d of %d recorded", share, flags, got, n)
		}
	}
}

// With OTEL_TRACES_SAMPLER set and no share declared, the operator's
// sampler decides (parentbased_* follows trusted callers).
func TestSamplerOfTheEnvironment(t *testing.T) {
	t.Setenv("OTEL_TRACES_SAMPLER", "parentbased_always_on")
	if s := sampler(nil); s != nil {
		t.Errorf("sampler %s, want the environment's", s.Description())
	}
}

// A client's Baggage is not taken in: it would be handed on as this
// service's own to the services that PHP calls.
func TestBaggageIsNotTakenIn(t *testing.T) {
	r := httptest.NewRequest("GET", "/users/7", nil)
	r.Header.Set("Baggage", "tenant=acme")
	ctx := propagator.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
	if b := baggage.FromContext(ctx); b.Len() != 0 {
		t.Errorf("a client's baggage was taken in: %s", b)
	}
}
