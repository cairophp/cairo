package telemetry

import (
	"fmt"
	"math/rand/v2"
	"os"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// sampler decides which traces a server records. A trace that a request
// brings along (its traceparent) is continued, but whether it is recorded
// is not the caller's to say: a client could have every request recorded,
// or none of its own. With a declared share, a trace that arrives is
// recorded by a draw of this process, and one that starts here by its
// trace id, as OpenTelemetry samples; with none, every trace is recorded.
// The spans that a recorded span makes in this process follow it.
//
// nil leaves the choice to OTEL_TRACES_SAMPLER: an operator whose callers
// are trusted (a mesh) can follow their decisions with parentbased_*.
func sampler(share *float64) sdktrace.Sampler {
	if share == nil {
		if os.Getenv("OTEL_TRACES_SAMPLER") != "" {
			return nil
		}
		return sdktrace.AlwaysSample()
	}
	arrived := drawn{share: *share}
	return sdktrace.ParentBased(sdktrace.TraceIDRatioBased(*share),
		sdktrace.WithRemoteParentSampled(arrived),
		sdktrace.WithRemoteParentNotSampled(arrived))
}

// drawn records a share of the spans it is asked about, by a draw: not by
// the trace id, which the caller chose.
type drawn struct{ share float64 }

func (d drawn) ShouldSample(p sdktrace.SamplingParameters) sdktrace.SamplingResult {
	decision := sdktrace.Drop
	if rand.Float64() < d.share {
		decision = sdktrace.RecordAndSample
	}
	return sdktrace.SamplingResult{Decision: decision, Tracestate: trace.SpanContextFromContext(p.ParentContext).TraceState()}
}

func (d drawn) Description() string { return fmt.Sprintf("Drawn{%g}", d.share) }
