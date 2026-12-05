package test

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The arguments of a Go operation cross as PHP values, not as JSON text: a
// list fills a list, an array with keys or a plain object is a map, an
// object that says how it is encoded is asked, a string may hold any bytes,
// and what cannot cross is refused in PHP.
func TestGoOperationArguments(t *testing.T) {
	raw := goArgs(t, "/args")
	var got map[string]string
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	for name, want := range map[string]string{
		"list":              "ok",
		"empty":             "ok",
		"null":              "ok",
		"not UTF-8":         "ok",
		"enum":              "ok",
		"JsonSerializable":  "ok",
		"string keys":       "a map does not fit",
		"keys out of order": "a map does not fit",
		"stdClass":          "a map does not fit",
		"int":               "an integer does not fit",
		"float":             "a float does not fit",
		"bool":              "a bool does not fit",
		"string":            "a string does not fit",
		"resource":          "ValueError",
		"too deep":          "ValueError",
		"holds itself":      "ValueError",
	} {
		if !strings.Contains(got[name], want) {
			t.Errorf("%s: %q, want %q", name, got[name], want)
		}
	}
}

// The answer of an operation that is called on its thread is written into
// room the caller has for a short one, and a longer answer comes in memory
// of its own: PHP gets each whole, at every length around that room, and so
// does a fiber, whose answer comes as an event.
func TestGoOperationAnswers(t *testing.T) {
	if raw := goArgs(t, "/answers"); string(raw) != "[]" {
		t.Errorf("answers that are not their operation's: %s", raw)
	}
}

// The answers of operations that many fibers of a thread ask for at once
// come as events from several goroutines at a time, and the memory of a
// short event that the thread has read is the next one's: each fiber gets
// its own answer whole, at every length around a short event's.
func TestAnswersOfManyFibersStayApart(t *testing.T) {
	if raw := goArgs(t, "/apart"); string(raw) != "[]" {
		t.Errorf("answers that are not their operation's: %s", raw)
	}
}

// goArgs serves testdata/go-args and returns the body of path.
func goArgs(t *testing.T, path string) []byte {
	t.Helper()
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "testdata/go-args/server.php", "--threads", "1", "--offload-threads", "1")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get("http://" + addr + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
