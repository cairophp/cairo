package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// SQLite's wait for a lock is a sleep between two looks at it, and suspends
// the fiber with no line of the app. The one who has the lock is often
// another request of the same thread, which then can go on and give it back:
// with the sleep on the thread neither of the two got anywhere until the busy
// timeout, a minute with PDO's default, and nobody else on the thread did.
func TestSQLiteWaitsForALockOnTheFiber(t *testing.T) {
	for _, with := range []string{"pdo", "sqlite3"} {
		t.Run(with, func(t *testing.T) {
			s := startSQLite(t)
			held := s.hold(t, with, "1000")
			start := time.Now()
			took, err := s.together(50, "/write?with="+with, "written")
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("50 requests that wait for a lock held for 1s, on one thread: %s", took.Round(time.Millisecond))
			if took > 3*time.Second {
				t.Errorf("took %s: the lock was not given back while they waited", took)
			}
			if err := <-held; err != nil {
				t.Error(err)
			}
			if since := time.Since(start); since > 3*time.Second {
				t.Errorf("the request with the lock took %s", since)
			}

			held = s.hold(t, with, "300")
			if body, err := s.fetch("/shared?with=" + with); err != nil || body != "a b c d" {
				t.Errorf("four tasks on one connection: %q, %v", body, err)
			}
			if err := <-held; err != nil {
				t.Error(err)
			}
		})
	}
}

// PDO's methods are every driver's: a thread that runs statements of MySQL
// and of SQLite in turn still suspends the fiber where SQLite waits.
func TestSQLiteWaitsBesideAnotherDriver(t *testing.T) {
	if os.Getenv("CAIRO_TEST_MYSQL") == "" {
		t.Skip("CAIRO_TEST_MYSQL is not set")
	}
	s := startSQLite(t)
	held := s.hold(t, "pdo", "1000")
	took, err := s.together(20, "/write?with=pdo&beside=mysql", "written")
	if err != nil {
		t.Fatal(err)
	}
	if took > 3*time.Second {
		t.Errorf("took %s: the lock was not given back while they waited", took)
	}
	if err := <-held; err != nil {
		t.Error(err)
	}
}

// A context that ends takes its fiber out of the wait at once: SQLite hears
// of nothing but its own timeout, 5 s here, and is at the end of it as soon
// as its sleeps take no time.
func TestSQLiteWaitEndsWithItsContext(t *testing.T) {
	for _, with := range []string{"pdo", "sqlite3"} {
		t.Run(with, func(t *testing.T) {
			s := startSQLite(t)
			held := s.hold(t, with, "1500")
			start := time.Now()
			body, err := s.fetch("/deadline?with=" + with)
			took := time.Since(start)
			if err != nil || body != "deadline" {
				t.Fatalf("got %q, %v", body, err)
			}
			if took > time.Second {
				t.Errorf("a wait with a deadline of 200ms took %s", took)
			}
			if err := <-held; err != nil {
				t.Error(err)
			}
			if body, err := s.fetch("/write?with=" + with); err != nil || body != "written" {
				t.Errorf("a write after it: %q, %v", body, err)
			}
		})
	}
}

// Connections that share a cache have a mutex in common, which SQLite keeps
// while it sleeps: a second fiber that came to it held the thread for good.
// Their waits stay on the thread, however the cache came to be shared and
// also when the app lists SQLite.
func TestSQLiteSharedCacheIsNotSuspended(t *testing.T) {
	for _, c := range []struct{ by, listed string }{{"name", ""}, {"name", "1"}, {"flag", ""}, {"attach", ""}, {"class", ""}} {
		t.Run(c.by+c.listed, func(t *testing.T) {
			t.Parallel()
			s := startSQLite(t, "CAIRO_TEST_LISTED="+c.listed)
			held := s.hold(t, "pdo", "300")
			done := make(chan error, 1)
			go func() {
				_, err := s.together(2, "/sharing?by="+c.by, "database is locked")
				done <- err
			}()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("the thread hangs")
			}
			if err := <-held; err != nil {
				t.Error(err)
			}
		})
	}
}

type sqliteServer struct{ nonblockingServer }

func startSQLite(t *testing.T, env ...string) sqliteServer {
	t.Helper()
	has := `exit(extension_loaded("pdo_sqlite") && extension_loaded("sqlite3") ? 0 : 1);`
	if err := exec.Command(cairoBin, "php", "-r", has).Run(); err != nil {
		t.Skip("the binary under test has no pdo_sqlite or no sqlite3")
	}
	return sqliteServer{serveOnOneThread(t, "testdata/nonblocking-sqlite/server.php",
		append(env, "CAIRO_TEST_SQLITE="+filepath.Join(t.TempDir(), "db.sqlite"))...)}
}

// hold has a request take the lock for ms and says how it ended. It returns
// once the lock is taken.
func (s sqliteServer) hold(t *testing.T, with, ms string) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := s.fetch("/hold?with=" + with + "&ms=" + ms)
		done <- err
	}()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if body, err := s.fetch("/free"); err != nil || time.Now().After(end) {
			t.Fatalf("nobody took the lock: %q, %v", body, err)
		} else if body == "taken" {
			return done
		}
	}
}
