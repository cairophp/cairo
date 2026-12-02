package test

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
)

// connection is what /connection answers: the server's id of the
// connection the request used, whether PDO says it is persistent, and from
// when to when the request held it.
type connection struct {
	ID         int     `json:"id"`
	Persistent bool    `json:"persistent"`
	From       float64 `json:"from"`
	To         float64 `json:"to"`
}

// overlap reports whether a and b held their connections at the same time.
func overlap(a, b connection) bool {
	return a.From < b.To && b.From < a.To
}

// persistentPDO serves examples/persistent-pdo on one PHP thread, for db
// (pgsql or mysql), and skips unless the tests have that database.
func persistentPDO(t *testing.T, db string) nonblockingServer {
	t.Helper()
	env := "CAIRO_TEST_PGSQL"
	if db == "mysql" {
		env = "CAIRO_TEST_MYSQL"
	}
	if os.Getenv(env) == "" {
		t.Skip(env + " is not set")
	}
	return serveOnOneThread(t, "../examples/persistent-pdo/server.php")
}

func (s nonblockingServer) connection(t *testing.T, db, sleep string) (connection, error) {
	body, err := s.fetch("/connection?db=" + db + "&sleep=" + sleep)
	if err != nil {
		return connection{}, err
	}
	var c connection
	decode(t, body, &c)
	return c, nil
}

// Requests of one thread that open a persistent PDO at the same moment:
// each gets a connection that no other request uses while it does, every
// request is answered, and the persistent connection is still there for
// the next request on its own.
func TestPersistentPDOOpenedByManyAtOnce(t *testing.T) {
	for _, db := range []string{"pgsql", "mysql"} {
		t.Run(db, func(t *testing.T) {
			s := persistentPDO(t, db)
			first, err := s.connection(t, db, "0")
			if err != nil {
				t.Fatal(err)
			}
			if !first.Persistent || first.ID == 0 {
				t.Fatalf("a request on its own got %+v", first)
			}
			for round := 0; round < 3; round++ {
				var wg sync.WaitGroup
				got := make(chan connection, 16)
				for i := 0; i < 16; i++ {
					wg.Add(1)
					go func() {
						defer wg.Done()
						c, err := s.connection(t, db, "0.2")
						if err != nil {
							t.Errorf("round %d: %v", round, err)
							return
						}
						got <- c
					}()
				}
				wg.Wait()
				close(got)
				var all []connection
				for c := range got {
					for _, other := range all {
						if c.ID == other.ID && overlap(c, other) {
							t.Errorf("round %d: two requests at once used connection %d", round, c.ID)
						}
					}
					all = append(all, c)
				}
			}
			again, err := s.connection(t, db, "0")
			if err != nil {
				t.Fatal(err)
			}
			if !again.Persistent || again.ID != first.ID {
				t.Errorf("after the rounds a request on its own got %+v, the persistent connection was %d", again, first.ID)
			}
		})
	}
}

// The tasks of one request that open the persistent connection at once
// each get a connection of their own as well.
func TestPersistentPDOOpenedByTasksOfOneRequest(t *testing.T) {
	s := persistentPDO(t, "pgsql")
	body, err := s.fetch("/tasks?db=pgsql&n=8&sleep=0.1")
	if err != nil {
		t.Fatal(err)
	}
	var got []connection
	decode(t, body, &got)
	if len(got) != 8 {
		t.Fatalf("8 tasks got %s", strings.TrimSpace(body))
	}
	for i, c := range got {
		for _, other := range got[:i] {
			if c.ID == other.ID && overlap(c, other) {
				t.Errorf("two tasks at once used connection %d", c.ID)
			}
		}
	}
	if _, err := s.fetch("/ping"); err != nil {
		t.Fatal(fmt.Errorf("after the tasks: %w", err))
	}
}
