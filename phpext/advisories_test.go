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

// A fake Packagist: a/b's p2 file (minified, as Composer 2 has it) with
// 1.0.0 at commit c1 and 1.1.0 at c2, and its advisories.
func fakePackagist(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/p2/a/b.json":
			w.Write([]byte(`{"minified": "composer/2.0", "packages": {"a/b": [
				{"version": "1.1.0", "source": {"reference": "c2"}, "dist": {"reference": "c2"}},
				{"version": "1.0.0", "source": {"reference": "c1"}, "dist": {"reference": "c1"}}
			]}}`))
		case "/advisories":
			w.Write([]byte(`{"advisories": {"a/b": [
				{"advisoryId": "OLD", "affectedVersions": "<1.1.0"},
				{"advisoryId": "NEW", "affectedVersions": ">=1.1.0"}
			]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func pin(version, commit string) []Extension {
	return []Extension{{Name: "b", PIE: "a/b", Version: version, Commit: commit}}
}

// The advisories are those of the version that Packagist has for the pinned
// commit, and a pin that names another commit's version says so.
func TestAdvisoriesAreThoseOfThePinnedCommit(t *testing.T) {
	srv := fakePackagist(t)
	got, notes, err := AdvisoriesOf(context.Background(), srv.Client(), srv.URL+"/advisories", srv.URL+"/p2/", pin("1.0.0", "c1"))
	if err != nil || len(notes) != 0 || len(got) != 1 || got[0].ID != "OLD" || got[0].Unread {
		t.Fatalf("1.0.0 at c1: %+v %q %v", got, notes, err)
	}
	if want := "a/b 1.0.0:  (, OLD) "; got[0].Line() != want {
		t.Errorf("line %q, want %q", got[0].Line(), want)
	}
	got, notes, err = AdvisoriesOf(context.Background(), srv.Client(), srv.URL+"/advisories", srv.URL+"/p2/", pin("1.0.0", "c2"))
	if err != nil || len(got) != 1 || got[0].ID != "NEW" || got[0].Unread {
		t.Fatalf("1.0.0 at c2: %+v %v", got, err)
	}
	want := "a/b: cairo.lock names version 1.0.0, but the pinned commit c2 is 1.1.0 on Packagist: its advisories are those of 1.1.0"
	if len(notes) != 1 || notes[0] != want {
		t.Errorf("notes %q, want %q", notes, want)
	}
}

// A commit that is no tagged version makes every advisory of its package one
// that may apply, and says so.
func TestAnUntaggedCommitMayHaveEveryAdvisory(t *testing.T) {
	srv := fakePackagist(t)
	got, notes, err := AdvisoriesOf(context.Background(), srv.Client(), srv.URL+"/advisories", srv.URL+"/p2/", pin("1.1.0", "c3"))
	if err != nil || len(got) != 2 || !got[0].Unread || !got[1].Unread {
		t.Fatalf("got %+v %v", got, err)
	}
	if want := "a/b is pinned at commit c3, which is no tagged version on Packagist: every advisory of it may apply"; len(notes) != 1 || notes[0] != want {
		t.Errorf("notes %q, want %q", notes, want)
	}
	if want := "Advisory NEW of a/b is pinned at commit c3, which is no tagged version on Packagist: it may apply.  "; got[0].Line() != want {
		t.Errorf("line %q, want %q", got[0].Line(), want)
	}
}

// A version that cannot be read makes every advisory of that package one
// that may apply, and the advisories of the other packages are as they are.
func TestAVersionThatCannotBeReadHidesNoOtherPackage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"advisories": {
			"a/b": [{"advisoryId": "X", "affectedVersions": "<2.0"}],
			"c/d": [{"advisoryId": "Y", "affectedVersions": "<2.0"}, {"advisoryId": "Z", "affectedVersions": ">=2.0"}]
		}}`))
	}))
	defer srv.Close()
	got, err := Advisories(context.Background(), srv.Client(), srv.URL, map[string]string{"a/b": "dev-main", "c/d": "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "X" || !got[0].Unread || got[1].ID != "Y" || got[1].Unread {
		t.Fatalf("got %+v, want X as one that may apply and Y as one that applies", got)
	}
	if want := `is pinned as version "dev-main", which cannot be read here`; got[0].Because != want {
		t.Errorf("because %q, want %q", got[0].Because, want)
	}
}
