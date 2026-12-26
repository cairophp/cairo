package test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cairophp/cairo/internal/grpcserver"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

// Datadog's tracer makes its root span for a PHP request, which in fiber
// mode is the thread's: every span of a request came as a trace of its own.
// With the extension loaded, each HTTP request, gRPC call and call of a
// handler from Go has its own trace, named by its route, and the tasks it
// starts are in it, while the requests of a thread wait side by side.
// CAIRO_TEST_DDTRACE names the extension (ddtrace-zts.so for the PHP of the
// binary under test), CAIRO_TEST_DDTRACE_SOURCES the tracer's PHP sources
// where it needs them; skipped without.

// traced is what the tracer had where the example's who() ran.
type traced struct {
	Trace string
	Root  string
}

type tracedAnswer struct {
	ID            string
	Before, After traced
	Resource      string
	Tasks         []traced
}

// serveDatadog serves file on one PHP thread with the tracer loaded and the
// lines in its php.ini, and a gRPC server at the address it returns.
func serveDatadog(t *testing.T, file string, lines ...string) (nonblockingServer, string) {
	t.Helper()
	ext := os.Getenv("CAIRO_TEST_DDTRACE")
	if ext == "" {
		t.Skip("CAIRO_TEST_DDTRACE is not set")
	}
	dir := t.TempDir()
	ini := "extension=" + ext + "\n" + strings.Join(lines, "")
	if sources := os.Getenv("CAIRO_TEST_DDTRACE_SOURCES"); sources != "" {
		ini += "datadog.trace.sources_path=" + sources + "\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "ddtrace.ini"), []byte(ini), 0o600); err != nil {
		t.Fatal(err)
	}
	grpcAddr := freeAddr()
	s := serveOnOneThread(t, file, "PHP_INI_SCAN_DIR="+dir, "CAIRO_GRPC="+grpcAddr)
	if err := waitFor(grpcAddr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	return s, grpcAddr
}

// inTheirOwnTraces checks that each answer had a trace of its own under a
// root span named root, with resource, before and after its waits, and that
// its tasks were in it.
func inTheirOwnTraces(t *testing.T, answers []tracedAnswer, root string, resource func(id string) string) {
	t.Helper()
	traces := map[string]bool{}
	for _, a := range answers {
		if a.Before.Root != root || a.Resource != resource(a.ID) {
			t.Errorf("%s: root span %q, resource %q", a.ID, a.Before.Root, a.Resource)
		}
		if a.Before.Trace == "" || a.After.Trace != a.Before.Trace {
			t.Errorf("%s: trace %q before its wait and %q after", a.ID, a.Before.Trace, a.After.Trace)
		}
		for _, task := range a.Tasks {
			if task.Trace != a.Before.Trace || task.Root != root {
				t.Errorf("%s: a task of it is in trace %q under %q, the call in %q", a.ID, task.Trace, task.Root, a.Before.Trace)
			}
		}
		traces[a.Before.Trace] = true
	}
	if len(traces) != len(answers) {
		t.Errorf("%d calls have %d traces", len(answers), len(traces))
	}
}

// Also where php.ini disables ini_set(): the tracer's settings for a thread
// whose PHP request lives on are the server's own to set.
func TestDatadogTraceForEachRequest(t *testing.T) {
	for name, lines := range map[string]string{"php.ini as it comes": "", "ini_set() disabled": "disable_functions=" + hardened + "\n"} {
		t.Run(name, func(t *testing.T) {
			s, _ := serveDatadog(t, "../examples/datadog/server.php", lines)
			const n = 10
			answers := make([]tracedAnswer, n)
			var wg sync.WaitGroup
			for i := 0; i < n; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					body, err := s.fetch(fmt.Sprintf("/who/%d", i))
					if err != nil {
						t.Error(err)
						return
					}
					decode(t, body, &answers[i])
				}()
			}
			wg.Wait()
			if !t.Failed() {
				inTheirOwnTraces(t, answers, "web.request", func(string) string { return "GET /who/{id}" })
			}
		})
	}
}

func TestDatadogTraceForEachGRPCCall(t *testing.T) {
	_, addr := serveDatadog(t, "../examples/datadog/server.php")
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	files, err := grpcserver.CompileProtos([]string{"../examples/greeter/proto/helloworld.proto"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := files.FindDescriptorByName("helloworld.Greeter")
	if err != nil {
		t.Fatal(err)
	}
	method := d.(protoreflect.ServiceDescriptor).Methods().ByName("SayHello")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	const n = 10
	answers := make([]tracedAnswer, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			in, out := dynamicpb.NewMessage(method.Input()), dynamicpb.NewMessage(method.Output())
			in.Set(in.Descriptor().Fields().ByName("name"), protoreflect.ValueOfString(fmt.Sprint(i)))
			if err := conn.Invoke(ctx, "/helloworld.Greeter/SayHello", in, out); err != nil {
				t.Error(err)
				return
			}
			text := out.Get(out.Descriptor().Fields().ByName("message")).String()
			if err := json.Unmarshal([]byte(text), &answers[i]); err != nil {
				t.Errorf("%v: %s", err, text)
			}
		}()
	}
	wg.Wait()
	if !t.Failed() {
		inTheirOwnTraces(t, answers, "grpc.server", func(string) string { return "helloworld.Greeter/SayHello" })
	}
}

func TestDatadogTraceForEachHandlerCall(t *testing.T) {
	needsNative(t)
	s, _ := serveDatadog(t, "testdata/datadog-calls/server.php")
	const n = 10
	var kicked struct{ ID int64 }
	body, err := s.fetch(fmt.Sprintf("/kick/%d", n))
	if err != nil {
		t.Fatal(err)
	}
	decode(t, body, &kicked)
	var run struct {
		Done     bool
		Outcomes []struct {
			Result tracedAnswer
			Kind   string
			Error  string
		}
	}
	for deadline := time.Now().Add(10 * time.Second); !run.Done; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the calls from Go did not end")
		}
		body, err := s.fetch(fmt.Sprintf("/kicked/%d", kicked.ID))
		if err != nil {
			t.Fatal(err)
		}
		decode(t, body, &run)
	}
	answers := make([]tracedAnswer, 0, n)
	for i, o := range run.Outcomes {
		if o.Kind != "" {
			t.Fatalf("call %d: %s: %s", i, o.Kind, o.Error)
		}
		answers = append(answers, o.Result)
	}
	inTheirOwnTraces(t, answers, "cairo.handler", func(string) string { return "datadog.who" })
}
