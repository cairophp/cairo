package test

import (
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

// A connection of a listed extension that says goodbye as it goes, while
// another fiber of its thread waits on the same descriptor: two fibers on
// one connection, which the server reports. The free handler runs from
// wherever the last reference went, so the report names that code, a
// function of the app or none (a file's own code), and no extension. The
// wait is refused, which that code can catch, and the request is answered.
func TestSharedConnectionIsReportedFromAFreeHandler(t *testing.T) {
	env := waitsExtension(t)
	server := serveConns(t, func(c *net.TCPConn) {
		var line string
		for {
			if _, err := fmt.Fscanln(c, &line); err != nil || line != "bye" {
				return
			}
			time.Sleep(100 * time.Millisecond)
			fmt.Fprintln(c, "bye")
		}
	})
	for from, function := range map[string]string{"function": "function={closure", "file": `function="(no function)"`} {
		t.Run(from, func(t *testing.T) {
			s := serveOnOneThread(t, "testdata/waits-ext/server.php", append(env, "CAIRO_NB_LEVEL=concurrent", "CAIRO_NB_LIST=waits")...)
			body, err := s.fetch("/farewell/shared?addr=" + server + "&from=" + from)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(body, `"refused":"socket is already in use by another fiber"`) {
				t.Errorf("the answer is %s, want the wait refused", body)
			}
			logs := s.logs.String()
			if !strings.Contains(logs, "two fibers of a PHP thread wait on one connection") || !strings.Contains(logs, function) || !strings.Contains(logs, `extension=""`) {
				t.Errorf("the server's log has no report of the shared connection with %s and no extension:\n%s", function, logs)
			}
		})
	}
}
