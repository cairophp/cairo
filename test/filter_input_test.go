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
// request's input in every mode: where Cairo's PHP builds the superglobals
// (fiber and isolated mode, a classic route) they answer as in a script,
// whose input PHP reads itself. A thread's next request finds its own input,
// not the one before's.
func TestFilterInputReadsTheRequest(t *testing.T) {
	ways := []struct {
		name  string
		start func(t *testing.T) string
	}{
		{"plain", func(t *testing.T) string { return startPlainClassic(t, 1) + "/filter.php" }},
		{"fibers", func(t *testing.T) string { return startRequestHeaders(t, "fibers") + "/filter" }},
		{"isolated", func(t *testing.T) string { return startRequestHeaders(t, "isolated") + "/filter" }},
		{"classic route", func(t *testing.T) string { return startRequestHeaders(t, "classic") + "/filter" }},
		{"declared", func(t *testing.T) string { return startClassic(t, 1) + "/filter.php" }},
		{"scripts in fiber mode", func(t *testing.T) string { return startFiberScripts(t, 1) + "/filter.php" }},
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
	// The values that a test can name, and the answers of the script that
	// PHP read the input of, which every other way has to give too.
	wants := []map[string]any{
		{
			"n": float64(7), "tags": []any{"x", "y"}, "deep": map[string]any{"a": map[string]any{"b": "1"}},
			"post": "posted", "cookie": "crumb", "method": "POST", "has": true, "has_not": false, "named": "many", "own": "POSTED",
		},
		{
			"n": nil, "tags": nil, "deep": nil, "post": nil, "cookie": nil, "method": "GET", "has": false, "has_not": false,
			"named": "many", "own": nil,
		},
	}
	var script [2]map[string]any
	for _, way := range ways {
		t.Run(way.name, func(t *testing.T) {
			url := way.start(t)
			post, _ := http.NewRequest(http.MethodPost, url+"?n=7&tags[]=x&tags[]=y&deep[a][b]=1", strings.NewReader("p=posted"))
			post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			post.Header.Set("Cookie", "c=crumb")
			next, _ := http.NewRequest(http.MethodGet, url, nil)
			for i, req := range []*http.Request{post, next} {
				got := ask(t, req)
				for name, want := range wants[i] {
					if !reflect.DeepEqual(got[name], want) {
						t.Errorf("%s: %s is %v, want %v", req.Method, name, got[name], want)
					}
				}
				if script[i] == nil {
					script[i] = got
				}
				if !reflect.DeepEqual(got, script[i]) {
					t.Errorf("%s: filter_input() found\n%v, and in a script\n%v", req.Method, got, script[i])
				}
			}
		})
	}
}
