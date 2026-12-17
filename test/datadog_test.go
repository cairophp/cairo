package test

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// Datadog's tracer makes its root span for a PHP request, which in fiber
// mode is the thread's: every span of a request came as a trace of its own.
// With the extension loaded, each request has its own trace, named by its
// route, and the tasks it starts are in it, while the requests of a thread
// wait side by side. CAIRO_TEST_DDTRACE names the extension (ddtrace-zts.so
// for the PHP of the binary under test), CAIRO_TEST_DDTRACE_SOURCES the
// tracer's PHP sources where it needs them; skipped without.
func TestDatadogTraceForEachRequest(t *testing.T) {
	ext := os.Getenv("CAIRO_TEST_DDTRACE")
	if ext == "" {
		t.Skip("CAIRO_TEST_DDTRACE is not set")
	}
	dir := t.TempDir()
	ini := "extension=" + ext + "\n"
	if sources := os.Getenv("CAIRO_TEST_DDTRACE_SOURCES"); sources != "" {
		ini += "datadog.trace.sources_path=" + sources + "\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "ddtrace.ini"), []byte(ini), 0o600); err != nil {
		t.Fatal(err)
	}
	s := serveOnOneThread(t, "../examples/datadog/server.php", "PHP_INI_SCAN_DIR="+dir)

	type seen struct {
		Trace string
		Root  string
	}
	type answer struct {
		ID            string
		Before, After seen
		Resource      string
		Tasks         []seen
	}
	const n = 10
	answers := make([]answer, n)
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
	if t.Failed() {
		return
	}
	traces := map[string]bool{}
	for _, a := range answers {
		if a.Before.Root != "web.request" || a.Resource != "GET /who/{id}" {
			t.Errorf("request %s: root span %q, resource %q", a.ID, a.Before.Root, a.Resource)
		}
		if a.Before.Trace == "" || a.After.Trace != a.Before.Trace {
			t.Errorf("request %s: trace %q before its wait and %q after", a.ID, a.Before.Trace, a.After.Trace)
		}
		for _, task := range a.Tasks {
			if task.Trace != a.Before.Trace || task.Root != "web.request" {
				t.Errorf("request %s: a task of it is in trace %q under %q, the request in %q", a.ID, task.Trace, task.Root, a.Before.Trace)
			}
		}
		traces[a.Before.Trace] = true
	}
	if len(traces) != n {
		t.Errorf("%d requests have %d traces", n, len(traces))
	}
}
