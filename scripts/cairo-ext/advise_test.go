package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cairophp/cairo/phpext"
)

// A strict build stops on an advisory that applies and on one whose
// versions cannot be read, which may apply, and says how many of each; a
// build that is not strict reports them and goes on.
func TestAdviseCountsWhatItCannotRead(t *testing.T) {
	answer := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/p2/a/b.json" {
			w.Write([]byte(`{"packages": {"a/b": [{"version": "1.0.0", "source": {"reference": "c1"}}]}}`))
			return
		}
		w.Write([]byte(answer))
	}))
	defer srv.Close()
	oldA, oldP := advisoriesURL, packagistURL
	advisoriesURL, packagistURL = srv.URL+"/advisories", srv.URL+"/p2/"
	defer func() { advisoriesURL, packagistURL = oldA, oldP }()
	exts := []phpext.Extension{{Name: "ext", PIE: "a/b", Version: "1.0.0", Commit: "c1"}}
	for _, c := range []struct {
		advisories string
		want       string // of a strict build: "" when it goes on
	}{
		{`{"advisoryId": "X", "affectedVersions": "dev-main"}`, "0 known vulnerabilities in the versions pinned and 1 advisories that could not be read"},
		{`{"advisoryId": "Y", "affectedVersions": "<1.0.1"}`, "1 known vulnerabilities in the versions pinned: nothing is built"},
		{`{"advisoryId": "X", "affectedVersions": "dev-main"}, {"advisoryId": "Y", "affectedVersions": "<1.0.1"}`, "1 known vulnerabilities in the versions pinned and 1 advisories that could not be read"},
		{`{"advisoryId": "Z", "affectedVersions": ">=2.0"}`, ""},
	} {
		answer = `{"advisories": {"a/b": [` + c.advisories + `]}}`
		err := advise(context.Background(), exts, true)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("strict, %s: %v, want %q", c.advisories, err, c.want)
		}
		if err := advise(context.Background(), exts, false); err != nil {
			t.Errorf("not strict, %s: %v", c.advisories, err)
		}
	}
}
