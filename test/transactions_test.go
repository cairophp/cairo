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

// said waits for what path answers once it answers anything: how something
// went that a request left running behind it.
func (s nonblockingServer) said(t *testing.T, path string) string {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		how, err := s.fetch(path)
		if err != nil {
			t.Fatal(err)
		}
		if how != "" {
			return how
		}
	}
	t.Fatalf("%s said nothing\n%s", path, s.logs.String())
	return ""
}

// logged waits until the log has line.
func (s nonblockingServer) logged(t *testing.T, line string) {
	t.Helper()
	waitUntil(t, "the log has "+line, func() bool { return strings.Contains(s.logs.String(), line) })
}

// A task that outlives its request (it runs under withoutCancel()) has its
// transactions for itself: the end of its request, which is past when the
// task begins one, does not end it, and one it leaves open is rolled back
// when the task ends.
func TestTransactionOfATaskThatOutlivesItsRequest(t *testing.T) {
	for _, db := range []string{"sqlite", "mysql", "pgsql"} {
		t.Run(db, func(t *testing.T) {
			if env := "CAIRO_TEST_" + strings.ToUpper(db); db != "sqlite" && os.Getenv(env) == "" {
				t.Skip(env + " is not set")
			}
			s := serveOnOneThread(t, "../examples/transactions/server.php", "CAIRO_TIMEOUT=1")
			first := s.kept(t, db)
			if _, err := s.fetch("/outlives?db=" + db); err != nil {
				t.Fatal(err)
			}
			if how := s.said(t, "/outlives/said?db="+db); how != "committed" {
				t.Fatalf("the transaction of a task that outlived its request: %s, want it committed\n%s", how, s.logs.String())
			}
			if k := s.kept(t, db); k.InTransaction || (k.Rows != nil && *k.Rows != *first.Rows+1) {
				t.Fatalf("after the task's commit the next request found %s, want no transaction and its row", k)
			}
			if _, err := s.fetch("/outlives?forgets&db=" + db); err != nil {
				t.Fatal(err)
			}
			if how := s.said(t, "/outlives/said?db="+db); how != "forgot" {
				t.Fatalf("the task that leaves its transaction open: %s\n%s", how, s.logs.String())
			}
			s.logged(t, "a task that outlived its request ended with a PDO transaction open: rolled back")
			if k := s.kept(t, db); k.InTransaction || (k.Rows != nil && *k.Rows != *first.Rows+1) {
				t.Fatalf("after a task that left its transaction open the next request found %s, want no transaction and no row of it", k)
			}
		})
	}
}

// A task that its request started and did not wait for begins a
// transaction while the request runs, and commits after the request has
// ended: the request's end leaves it to the task, which commits it. On
// SQLite, whose calls do not wait: on MySQL and PostgreSQL the task's next
// query after its request has ended waits under the request's context,
// which has ended, so such a task ends there in any case.
func TestTransactionOfARunningTaskIsTheTasks(t *testing.T) {
	for _, db := range []string{"sqlite"} {
		t.Run(db, func(t *testing.T) {
			s := serveOnOneThread(t, "../examples/transactions/server.php", "CAIRO_TIMEOUT=1", "CAIRO_TIME_SLICE=5ms")
			first := s.kept(t, db)
			if _, err := s.fetch("/task-in-flight?db=" + db); err != nil {
				t.Fatal(err)
			}
			if how := s.said(t, "/outlives/said?db="+db); how != "committed" {
				t.Fatalf("the task's transaction: %s, want it committed\n%s", how, s.logs.String())
			}
			if k := s.kept(t, db); k.InTransaction || (k.Rows != nil && *k.Rows != *first.Rows+1) {
				t.Fatalf("after the task's commit the next request found %s, want no transaction and its row", k)
			}
		})
	}
}

// An offload thread runs the jobs of every request in its one PHP request:
// a transaction that a job left open on a connection the thread keeps is
// rolled back when the job ends, and the next job finds none.
func TestTransactionOfAnOffloadJobEndsWithIt(t *testing.T) {
	s := serveOnOneThread(t, "../examples/transactions/server.php")
	if body, err := s.fetch("/job/forgets"); err != nil || body != "began\n" {
		t.Fatalf("the job that leaves a transaction open: %q, %v", body, err)
	}
	s.logged(t, "an offload job ended with a PDO transaction open: rolled back")
	body, err := s.fetch("/job/finds")
	if err != nil {
		t.Fatalf("the next job on that thread: %v\n%s", err, s.logs.String())
	}
	var found struct {
		Began bool `json:"began"`
		Rows  int  `json:"rows"`
	}
	decode(t, body, &found)
	if !found.Began || found.Rows != 0 {
		t.Fatalf("the next job found %s, want a transaction of its own and no row of the job before", body)
	}
}

// A pool's connection that is back has no transaction of the request that
// had it, also when that request ended one with SQL, which nobody saw end:
// the end of that request leaves alone the transaction that the next one
// began on the connection with SQL.
func TestTransactionEndedWithSQLLeavesThePooledConnection(t *testing.T) {
	for _, db := range []string{"mysql", "pgsql"} {
		t.Run(db, func(t *testing.T) {
			if env := "CAIRO_TEST_" + strings.ToUpper(db); os.Getenv(env) == "" {
				t.Skip(env + " is not set")
			}
			s := serveOnOneThread(t, "../examples/transactions/server.php", "CAIRO_TIMEOUT=5")
			first := make(chan error, 1)
			go func() {
				_, err := s.fetch("/pool/first?db=" + db)
				first <- err
			}()
			body, err := s.fetch("/pool/next?db=" + db)
			if err != nil {
				t.Fatalf("the request that took the pool's connection: %v\n%s", err, s.logs.String())
			}
			if err := <-first; err != nil {
				t.Fatal(err)
			}
			var next keptConnection
			decode(t, body, &next)
			if !next.InTransaction {
				t.Fatalf("the transaction that the next request began with SQL was gone before its commit\n%s", s.logs.String())
			}
		})
	}
}

// A request ends with its transaction open on a connection where its task
// waits on a query: Cairo's rollback does not enter the database's library
// in the middle of the task's call, and the log says why.
func TestRollbackLeavesAConnectionThatATaskWaitsOn(t *testing.T) {
	if os.Getenv("CAIRO_TEST_PGSQL") == "" {
		t.Skip("CAIRO_TEST_PGSQL is not set")
	}
	s := serveOnOneThread(t, "../examples/transactions/server.php", "CAIRO_TIMEOUT=2")
	if _, err := s.fetch("/rollback-while-a-task-waits?db=pgsql"); err != nil {
		t.Fatal(err)
	}
	want := "another fiber waits on this connection: its transaction ends with the connection"
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(s.logs.String(), want); {
		if time.Now().After(deadline) {
			t.Fatalf("the log does not say %q:\n%s", want, s.logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if strings.Contains(s.logs.String(), "socket is already in use by another fiber") {
		t.Errorf("the rollback reached the connection's socket:\n%s", s.logs.String())
	}
}
