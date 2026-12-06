package test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"
)

// localeAnswer is what examples/request-local answers at /locale.
type localeAnswer struct {
	Status int `json:"-"`
	Before string
	After  struct{ Default, Formatter string }
}

func getLocale(addr, set string) (localeAnswer, error) {
	var a localeAnswer
	url := fmt.Sprintf("http://%s/locale", addr)
	if set != "" {
		url += "?set=" + set
	}
	resp, err := http.Get(url)
	if err != nil {
		return a, err
	}
	defer resp.Body.Close()
	if a.Status = resp.StatusCode; a.Status != http.StatusOK {
		return a, nil
	}
	return a, json.NewDecoder(resp.Body).Decode(&a)
}

// PHP's default locale is the request's own in fiber mode, where 50
// requests that each set theirs and wait 200 ms run side by side on ONE PHP
// thread: each starts with what server.php set, and reads its own to the
// end, in PHP code and in PHP's own formatters.
func TestDefaultLocaleIsTheRequestsInFiberMode(t *testing.T) {
	addr := startRequestLocal(t, "fibers")
	if a, err := getLocale(addr, ""); err != nil {
		t.Fatal(err)
	} else if a.Status == http.StatusNotImplemented {
		t.Skip("this PHP has no ext/intl")
	}
	locales := []string{"fr_FR", "en_GB", "ja_JP", "ar_EG", "pt_BR"}
	const n = 50
	answers := make([]localeAnswer, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := time.Now()
	for i := range n {
		wg.Go(func() { answers[i], errs[i] = getLocale(addr, locales[i%len(locales)]) })
	}
	wg.Wait()
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Errorf("%d requests that each wait 200 ms took %v on one PHP thread", n, took)
	}
	for i, a := range answers {
		want := locales[i%len(locales)]
		if errs[i] != nil {
			t.Fatalf("request %d: %v", i, errs[i])
		}
		if a.Before != "de_DE" || a.After.Default != want || a.After.Formatter != want {
			t.Errorf("request %d set %s: started with %q, ended with %q and a formatter of %q", i, want, a.Before, a.After.Default, a.After.Formatter)
		}
	}
	// What the last of them set ended with it.
	a, err := getLocale(addr, "")
	if err != nil {
		t.Fatal(err)
	}
	if a.Before != "de_DE" || a.After.Default != "de_DE" || a.After.Formatter != "de_DE" {
		t.Errorf("a request that sets no locale had %q, then %q and a formatter of %q, want server.php's de_DE", a.Before, a.After.Default, a.After.Formatter)
	}
}
