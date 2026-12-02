package test

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// filter_input(), filter_input_array() and filter_has_var() read the
// request's input wherever the superglobals are the request's: in isolated
// mode and in a classic route, whose superglobals Cairo's PHP builds, and
// in a script, whose input PHP reads itself. A thread's next request finds
// its own input, not the one before's.
func TestFilterInputReadsTheRequest(t *testing.T) {
	ways := []struct {
		name  string
		start func(t *testing.T) string
	}{
		{"isolated", func(t *testing.T) string { return startRequestHeaders(t, "isolated") + "/filter" }},
		{"classic route", func(t *testing.T) string { return startRequestHeaders(t, "classic") + "/filter" }},
		{"declared", func(t *testing.T) string { return startClassic(t, 1) + "/filter.php" }},
		{"plain", func(t *testing.T) string { return startPlainClassic(t, 1) + "/filter.php" }},
	}
	ask := func(t *testing.T, req *http.Request) map[string]any {
		t.Helper()
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		var out map[string]any
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("status %d, %s: %v", resp.StatusCode, body, err)
		}
		return out
	}
	for _, way := range ways {
		t.Run(way.name, func(t *testing.T) {
			url := way.start(t)
			req, _ := http.NewRequest(http.MethodPost, url+"?n=7&tags[]=x&tags[]=y&deep[a][b]=1", strings.NewReader("p=posted"))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Cookie", "c=crumb")
			want := map[string]any{
				"n": float64(7), "tags": []any{"x", "y"}, "deep": map[string]any{"a": map[string]any{"b": "1"}},
				"post": "posted", "cookie": "crumb", "method": "POST", "has": true, "has_not": false,
			}
			if got := ask(t, req); !reflect.DeepEqual(got, want) {
				t.Errorf("filter_input() found %v, want %v", got, want)
			}
			req, _ = http.NewRequest(http.MethodGet, url, nil)
			want = map[string]any{
				"n": nil, "tags": nil, "deep": nil, "post": nil, "cookie": nil, "method": "GET", "has": false, "has_not": false,
			}
			if got := ask(t, req); !reflect.DeepEqual(got, want) {
				t.Errorf("the thread's next request: filter_input() found %v, want %v", got, want)
			}
		})
	}
}
