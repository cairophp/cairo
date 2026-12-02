package test

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// keptConnection is what /state answers of examples/transactions: the
// connection that the thread keeps, as the next request finds it.
type keptConnection struct {
	InTransaction bool `json:"in_transaction"`
	Rows          *int `json:"rows"`
	Connection    int  `json:"connection"`
}

func (k keptConnection) String() string {
	rows := "no table"
	if k.Rows != nil {
		rows = fmt.Sprint(*k.Rows, " rows")
	}
	return fmt.Sprintf("connection %d, in a transaction: %v, %s", k.Connection, k.InTransaction, rows)
}

func (s nonblockingServer) kept(t *testing.T, db string) keptConnection {
	t.Helper()
	body, err := s.fetch("/state?db=" + db)
	if err != nil {
		t.Fatal(err)
	}
	var k keptConnection
	decode(t, body, &k)
	return k
}

// status answers the status of path, for a client that waits no longer
// than patience (0 when it left first).
func (s nonblockingServer) status(path string, patience time.Duration) int {
	client := http.Client{Timeout: patience}
	resp, err := client.Get("http://" + s.addr + path)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

// rolledBack waits until the log tells of n transactions that a request left
// open. The request was answered before: until its rollback is through, the
// connection is still in its hands.
func (s nonblockingServer) rolledBack(t *testing.T, n int) {
	t.Helper()
	const told = "ended with a PDO transaction open: rolled back"
	for deadline := time.Now().Add(5 * time.Second); strings.Count(s.logs.String(), told) < n; {
		if time.Now().After(deadline) {
			t.Fatalf("the log tells of fewer than %d transactions that were left open:\n%s", n, s.logs.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A connection that outlives its request has no transaction of that request
// left on it, however the request ended: with an exception past the commit,
// at its deadline, or with a client that left, whose rollBack() on the way
// out still reaches the database and leaves the connection in use. In fiber
// and in isolated mode: both keep a thread's connections between requests.
// And where requests overlap, the end of one leaves alone the transaction
// that another began on a connection it had used.
func TestTransactionEndsWithItsRequest(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated"} {
		for _, db := range []string{"sqlite", "mysql", "pgsql"} {
			t.Run(mode+"/"+db, func(t *testing.T) {
				if env := "CAIRO_TEST_" + strings.ToUpper(db); db != "sqlite" && os.Getenv(env) == "" {
					t.Skip(env + " is not set")
				}
				s := serveOnOneThread(t, "../examples/transactions/server.php", "CAIRO_TIMEOUT=1", "CAIRO_CONCURRENCY="+mode)
				s.leavesNoTransaction(t, db)
				if mode == "fibers" {
					s.leavesTheNextTransaction(t, db)
				}
			})
		}
	}
}

func (s nonblockingServer) leavesNoTransaction(t *testing.T, db string) {
	t.Helper()
	first := s.kept(t, db)
	clean := func(after string, rows int) {
		t.Helper()
		k := s.kept(t, db)
		if k.InTransaction || k.Connection != first.Connection || (k.Rows != nil && *k.Rows != rows) {
			t.Fatalf("after %s the next request found %s, want no transaction, connection %d and %d rows\n%s",
				after, k, first.Connection, rows, s.logs.String())
		}
	}

	if code := s.status("/forgot?db="+db, 5*time.Second); code != 500 {
		t.Fatalf("/forgot answered %d, want 500", code)
	}
	s.rolledBack(t, 1)
	clean("an exception past the commit", 0)

	if code := s.status("/overdue?db="+db, 5*time.Second); code != 504 {
		t.Fatalf("/overdue answered %d, want 504", code)
	}
	s.rolledBack(t, 2)
	clean("a deadline", 0)

	if code := s.status("/left?db="+db, 100*time.Millisecond); code != 0 {
		t.Fatalf("/left answered %d to a client that left", code)
	}
	how, deadline := "", time.Now().Add(5*time.Second)
	for how == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		var err error
		if how, err = s.fetch("/left/rollback?db=" + db); err != nil {
			t.Fatal(err)
		}
	}
	if how != "rolled back" {
		t.Fatalf("rollBack() after the client left: %q, want it rolled back\n%s", how, s.logs.String())
	}
	clean("a client that left", 0)

	if code := s.status("/commit?db="+db, 5*time.Second); code != 200 {
		t.Fatalf("/commit answered %d", code)
	}
	clean("a commit", 1)
}

func (s nonblockingServer) leavesTheNextTransaction(t *testing.T, db string) {
	t.Helper()
	before := s.kept(t, db)
	first := make(chan error, 1)
	go func() {
		_, err := s.fetch("/handover?db=" + db)
		first <- err
	}()
	if body, err := s.fetch("/taken?db=" + db); err != nil || body != "committed\n" {
		t.Fatalf("the request that took the connection over: %q, %v, want its commit to work", body, err)
	}
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if k := s.kept(t, db); k.InTransaction || (k.Rows != nil && *k.Rows != *before.Rows+2) {
		t.Fatalf("after a connection was handed on the next request found %s, want no transaction and both writes", k)
	}
}
