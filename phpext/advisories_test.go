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

func TestAdvisoriesFailsWhenItCannotRead(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"advisories": {"a/b": [{"advisoryId": "X", "affectedVersions": "dev-main"}]}}`))
	}))
	defer srv.Close()
	if _, err := Advisories(context.Background(), srv.Client(), srv.URL, map[string]string{"a/b": "1.0.0", "c/d": "1.0.0"}); err == nil {
		t.Fatal("an advisory that cannot be read was left out")
	}
}
