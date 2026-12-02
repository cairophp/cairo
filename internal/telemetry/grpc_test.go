package telemetry

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The code label of the gRPC metrics is one of gRPC's seventeen codes: a
// call that ends with any other number, which the server it called may have
// chosen, adds no series of its own.
func TestGRPCMetricsLabels(t *testing.T) {
	tel, err := Start(context.Background(), Options{Metrics: true, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tel.Shutdown(context.Background()) })
	measure := tel.metrics.measureGRPC(func(string) bool { return true })
	info := &grpc.StreamServerInfo{FullMethod: "/shop.Orders/Get"}
	end := func(err error) {
		_ = measure(nil, nil, info, func(any, grpc.ServerStream) error { return err })
	}
	end(nil)
	end(status.Error(codes.NotFound, "no such order"))
	for i := 0; i < 50; i++ {
		end(status.Error(codes.Code(17+i*1000), "made up"))
	}
	rec := httptest.NewRecorder()
	tel.Scrape().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body, _ := io.ReadAll(rec.Result().Body)
	metrics := string(body)
	for _, want := range []string{
		`cairo_grpc_call_duration_seconds_count{code="OK",method="shop.Orders/Get"} 1`,
		`cairo_grpc_call_duration_seconds_count{code="NotFound",method="shop.Orders/Get"} 1`,
		`cairo_grpc_call_duration_seconds_count{code="Unknown",method="shop.Orders/Get"} 50`,
	} {
		if !strings.Contains(metrics, want) {
			t.Errorf("no %s", want)
		}
	}
	if n := strings.Count(metrics, "cairo_grpc_call_duration_seconds_count{"); n != 3 {
		t.Errorf("%d series of gRPC calls, want 3", n)
	}
}
