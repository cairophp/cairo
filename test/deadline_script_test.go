package test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// A shutdown function can be one of PHP's own, which has no PHP code below
// it: the deadline that is found passed as it returns has nothing to stop.
// The server died there (PHP throws an unwind into a frame that is not
// there), whether the script had been told of its deadline or not.
func TestTheDeadlineAfterAShutdownFunctionOfPHPs(t *testing.T) {
	addr := freeAddr()
	base := startScripts(t, addr, []string{"testdata/deadline-script", "--listen", addr, "--threads", "1", "--timeout", "300ms"}, nil)
	client := &http.Client{}
	for _, query := range []string{"?after&wait=2000000", "?after"} {
		if resp, body := classicGet(t, client, base+"/shutdown.php"+query); resp.StatusCode != http.StatusGatewayTimeout {
			t.Errorf("%s: %d %q, want a 504", query, resp.StatusCode, body)
		}
		// The thread answers again once the function has ended: a request
		// that waited for it past its own deadline has a 504 too.
		waitUntil(t, "the thread answers after "+query, func() bool {
			resp, body := classicGet(t, client, base+"/shutdown.php")
			return resp.StatusCode == http.StatusOK && body == "page"
		})
	}
}

// The class of the deadline's exception loads as it is thrown, in a script
// that has used nothing of Cairo until then. The deadline does not stop that
// load: about every second script got an Exception in its place, which no
// catch for DeadlineExceeded takes.
func TestAWaitOfAScriptEndsWithDeadlineExceeded(t *testing.T) {
	addr, ends := freeAddr(), filepath.Join(t.TempDir(), "ends")
	base := startScripts(t, addr, []string{"testdata/deadline-script", "--listen", addr, "--threads", "4", "--timeout", "200ms"}, []string{"ENDS=" + ends})
	const each, rounds = 4, 10
	for range rounds {
		var wg sync.WaitGroup
		for range each {
			wg.Go(func() {
				if resp, err := http.Get(base + "/wait.php"); err != nil {
					t.Error(err)
				} else {
					resp.Body.Close()
				}
			})
		}
		wg.Wait()
	}
	var got []string
	waitUntil(t, "every script has noted its end", func() bool {
		data, _ := os.ReadFile(ends)
		got = strings.Fields(strings.ReplaceAll(string(data), " after ", "<"))
		return len(got) == each*rounds
	})
	for _, end := range got {
		if end != `Cairo\Context\DeadlineExceeded` {
			t.Fatalf("a wait ended with %s, want one Cairo\\Context\\DeadlineExceeded: %v", end, got)
		}
	}
}

// The deadline does not stop the load of the runtime in the middle, in a
// thread's first request as in its later ones: about one script of 150 that
// ran out of time in its server's first request got an Exception in the place
// of DeadlineExceeded, and a runtime that was half there.
func TestTheRuntimesLoadIsNotStoppedInAThreadsFirstRequest(t *testing.T) {
	addr := freeAddr()
	base := startScripts(t, addr, []string{"testdata/deadline-script", "--listen", addr, "--threads", "1"}, nil)
	for i := range 3 {
		if _, body := classicGet(t, http.DefaultClient, base+"/runtime.php"); body != "yes" {
			t.Errorf("request %d: the runtime counts the file that loads it as its own: %q, want yes", i+1, body)
		}
	}
}
