package test

import (
	"fmt"
	"io"
	"net/http"
	"testing"
)

// A script's answer has the status the script set whether it goes in one
// piece or is sent as it is written (flush()): every status that a body
// follows, and for a number that is no status at all the same 500.
func TestAScriptsStatusIsTheSameStreamed(t *testing.T) {
	statuses := map[int]int{150: 200, 200: 200, 404: 404, 599: 599, 600: 600, 999: 999, 99: 500, 1000: 500}
	get := func(t *testing.T, url string) (int, string) {
		t.Helper()
		resp, err := http.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	check := func(t *testing.T, base string) {
		t.Helper()
		for code, want := range statuses {
			url := fmt.Sprintf("%s/status.php?code=%d", base, code)
			status, body := get(t, url)
			if status != want || (want != 500 && body != fmt.Sprintf("body-%d", code)) {
				t.Errorf("status %d in one piece: %d %q, want %d and the body", code, status, body, want)
			}
			status, body = get(t, url+"&flush=1")
			if status != want || (want != 500 && body != fmt.Sprintf("body-%d-more", code)) {
				t.Errorf("status %d streamed: %d %q, want %d and the whole body", code, status, body, want)
			}
		}
	}
	eachClassic(t, 1, check)
	t.Run("answered by Cairo's PHP", func(t *testing.T) {
		s := serveOnOneThread(t, "testdata/script-status/server.php")
		check(t, "http://"+s.addr)
	})
}
