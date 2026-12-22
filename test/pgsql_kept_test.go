package test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"sync"
	"testing"
	"time"
)

// A connection made with 'cairo.keep_statements' has the server prepare a
// statement at its fifth use, once, under a name of the connection's own;
// one made without it has nothing prepared. The answers are the same.
func TestPgsqlKeepsStatements(t *testing.T) {
	pgsqlEnv(t)
	type reply struct {
		Answers  []int `json:"answers"`
		After4   int   `json:"after4"`
		After6   int   `json:"after6"`
		After12  int   `json:"after12"`
		Named    bool  `json:"named"`
		OwnNames bool  `json:"own_names"`
	}
	answers := []int{100, 101, 102, 103, 100, 101, 100, 101, 102, 103, 104, 105}
	for _, c := range []struct {
		path string
		want reply
	}{
		{"/pgsql/kept", reply{Answers: answers, After4: 0, After6: 1, After12: 1, Named: true, OwnNames: true}},
		{"/pgsql/kept?keep=0", reply{Answers: answers}},
	} {
		var got reply
		raw := get(t, c.path)
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatalf("%s: %s: %v", c.path, raw, err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s = %+v, want %+v", c.path, got, c.want)
		}
	}
}

// What takes a kept statement away is not seen by the code that runs it:
// the statement is run again as it came.
func TestPgsqlKeptStatementThatIsGone(t *testing.T) {
	pgsqlEnv(t)
	for _, c := range []struct {
		how  string
		want string
	}{
		{"deallocate", `{"answers":[1],"kept":0,"kept_again":1}`},
		{"thrice", `{"answers":[1,1,1],"kept":0}`},
		{"columns", `{"row":{"a":7,"b":9},"kept":0}`},
		{"transaction", `{"inside":[1],"in_transaction":true,"answers":[1]}`},
		// An error of the statement's own, here with the SQLSTATE of the plan
		// cache's refusal, is not run again: six uses, six runs.
		{"error", `{"error":"0A000","runs":6,"kept":1}`},
	} {
		if got := get(t, "/pgsql/kept/lost?how="+c.how); got != c.want {
			t.Errorf("how=%s: %s, want %s", c.how, got, c.want)
		}
	}
}

// A connection keeps 256 statements, the one used longest ago makes room,
// and a statement of more than 16 KiB is never kept.
func TestPgsqlKeptStatementsAreBounded(t *testing.T) {
	pgsqlEnv(t)
	if got, want := get(t, "/pgsql/kept/bounds"), `{"kept":256,"first":[0],"long":0}`; got != want {
		t.Errorf("/pgsql/kept/bounds = %s, want %s", got, want)
	}
}

// A persistent connection keeps its statements only for a PDO that asks.
func TestPgsqlKeptStatementsOfAPersistentConnection(t *testing.T) {
	pgsqlEnv(t)
	if got, want := get(t, "/pgsql/kept/persistent"), `{"kept":1,"same":true,"kept_after":0,"kept_unasked":0}`; got != want {
		t.Errorf("/pgsql/kept/persistent = %s, want %s", got, want)
	}
}

// A deadline ends the wait of a kept statement and cuts its connection, as
// for a statement that goes as it came.
func TestPgsqlKeptStatementEndsAtItsDeadline(t *testing.T) {
	pgsqlEnv(t)
	if got, want := get(t, "/pgsql/kept/deadline"), `{"cut":"deadline","in_time":true,"next":"failed"}`; got != want {
		t.Errorf("/pgsql/kept/deadline = %s, want %s", got, want)
	}
}

// 50 requests each run a kept statement that sleeps for a second; on one
// PHP thread they overlap.
func TestPgsqlKeptStatementDoesNotBlockTheThread(t *testing.T) {
	pgsqlEnv(t)
	const n = 50
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: n, MaxConnsPerHost: n}}
	start := time.Now()
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := client.Get("http://" + httpAddr + "/pgsql/kept/sleep?seconds=1")
			if err != nil {
				errs <- err
				return
			}
			defer resp.Body.Close()
			b, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != 200 || string(b) != `{"answer":42,"kept":1}` {
				errs <- fmt.Errorf("status %d body %q", resp.StatusCode, b)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	took := time.Since(start)
	t.Logf("%d kept statements running pg_sleep(1), on 1 PHP thread: %s", n, took.Round(time.Millisecond))
	if took > 3*time.Second {
		t.Fatalf("took %s; a kept statement blocked the thread", took)
	}
}
