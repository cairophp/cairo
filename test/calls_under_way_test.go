package test

import (
	"fmt"
	"strings"
	"testing"
)

// PHP's own functions that call the app's code, which waits there (a
// __wakeup() that connects, a comparison that asks a database): eight
// requests at a time on one PHP thread, again and again. Each has its own
// answer. serialize() and array_multisort() went on in memory that another
// request had freed, which ended the server.
func TestCallsThatWaitInTheAppsCodeAreApart(t *testing.T) {
	p := serveProgram(t, "", []string{"--threads", "1", "testdata/calls/server.php"})
	for path, want := range map[string]string{
		"/serialize": "?-1 ?-2 ?",
		"/usort":     "?-1 ?-2 ?-3 ?-4",
		"/multisort": "?-1 ?-2 ?-3 123",
		"/replace":   "?? 1? 2? 3?",
	} {
		for range 6 {
			var paths []string
			for _, who := range "abcdefgh" {
				paths = append(paths, path+"/"+string(who))
			}
			for i, got := range p.together(paths...) {
				if want := strings.ReplaceAll(want, "?", string("abcdefgh"[i])); got != want {
					t.Fatalf("%s: %q, want %q\n%s", paths[i], got, want, p.logs.String())
				}
			}
		}
	}
	if status := p.stop(); status != 0 {
		t.Errorf("exit status %d", status)
	}
}

// A class whose autoloader waits is there for every request that asks for it
// meanwhile, and is loaded once.
func TestAClassThatAnotherRequestLoadsIsWaitedFor(t *testing.T) {
	p := serveProgram(t, "", []string{"--threads", "1", "testdata/calls/server.php"})
	for n := range 5 {
		path := fmt.Sprintf("/autoload/%d", n)
		for _, got := range p.together(path, path, path, path) {
			if want := fmt.Sprintf("Made%d", n); got != want {
				t.Errorf("%s: %q, want %q", path, got, want)
			}
		}
	}
}

// PHP's own waits work in a destructor, where PHP before 8.4 lets no fiber
// switch: they wait with the thread there.
func TestADestructorCanWait(t *testing.T) {
	p := serveProgram(t, "", []string{"--threads", "1", "testdata/calls/server.php"})
	if got := p.get("/destructor"); got != `["bye"]` {
		t.Errorf("the destructor did %s\n%s", got, p.logs.String())
	}
}
