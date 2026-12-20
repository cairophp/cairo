package phpext

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAdvisories(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query()["packages[]"]; len(got) != 2 {
			t.Errorf("asked for %v", got)
		}
		w.Write([]byte(`{"advisories": {
			"mongodb/mongodb-extension": [
				{"advisoryId": "PKSA-1", "title": "a", "affectedVersions": ">=1.0.0,<1.21.16|>=2.0.0,<2.1.16|>=2.2.0,<2.5.10", "severity": "medium"},
				{"advisoryId": "PKSA-2", "title": "b", "affectedVersions": "<1.21.2", "severity": "medium"}
			],
			"other/package": [{"advisoryId": "PKSA-3", "affectedVersions": "*"}]
		}}`))
	}))
	defer srv.Close()
	got, err := Advisories(context.Background(), srv.Client(), srv.URL, map[string]string{
		"mongodb/mongodb-extension": "2.5.9", "phpredis/phpredis": "6.3.0",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "PKSA-1" || got[0].Package != "mongodb/mongodb-extension" {
		t.Fatalf("got %+v", got)
	}
	got, _ = Advisories(context.Background(), srv.Client(), srv.URL, map[string]string{
		"mongodb/mongodb-extension": "2.6.0", "phpredis/phpredis": "6.3.0",
	})
	if len(got) != 0 {
		t.Fatalf("a fixed version: %+v", got)
	}
}

// An advisory whose affected versions cannot be read may apply: it is
// returned, marked, beside the ones that do apply, and hides none of them.
func TestAnAdvisoryThatCannotBeReadIsReturned(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"advisories": {"a/b": [
			{"advisoryId": "X", "affectedVersions": "dev-main"},
			{"advisoryId": "Y", "affectedVersions": "<1.0.1"},
			{"advisoryId": "Z", "affectedVersions": ">=2.0"}
		]}}`))
	}))
	defer srv.Close()
	got, err := Advisories(context.Background(), srv.Client(), srv.URL, map[string]string{"a/b": "1.0.0", "c/d": "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "X" || !got[0].Unread || got[1].ID != "Y" || got[1].Unread {
		t.Fatalf("got %+v, want X as unread and Y as one that applies", got)
	}
}

// A pinned version that is no version is an error: nothing can be compared.
func TestAdvisoriesOfAVersionThatIsNone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"advisories": {"a/b": [{"advisoryId": "Y", "affectedVersions": "<1.0.1"}]}}`))
	}))
	defer srv.Close()
	if _, err := Advisories(context.Background(), srv.Client(), srv.URL, map[string]string{"a/b": "dev-main"}); err == nil {
		t.Fatal("no error for a version that cannot be compared")
	}
}
