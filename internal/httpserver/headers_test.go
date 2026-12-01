package httpserver

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// PHP gets the headers whose names are letters, digits and "-", and
// neither Proxy nor a Host field: no other name can take the place of one
// that a proxy or Go set.
func TestHeadersThatReachPHP(t *testing.T) {
	var got http.Header
	h := cleanHeaders(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { got = req.Header }))
	req := httptest.NewRequest("GET", "/", nil)
	for name, value := range map[string]string{
		"X-Forwarded-For":  "10.0.0.1",
		"X_Forwarded_For":  "6.6.6.6",
		"X.Forwarded.For":  "6.6.6.6",
		"X_Sendfile_Type":  "X-Accel-Redirect",
		"X_Accel_Mapping":  "/=/x/",
		"Proxy":            "http://proxy.example:8080",
		"Host":             "other.example",
		"Content_Length":   "999",
		"X Spaced":         "1",
		"Accept-Language":  "ar",
		"X-Request-Id-2":   "abc",
		"Sec-Fetch-Mode":   "cors",
		"X-Forwarded-For_": "6.6.6.6",
	} {
		req.Header[http.CanonicalHeaderKey(name)] = []string{value}
	}
	req.Header["proxy"] = []string{"http://proxy.example:8080"} // HTTP/2 has names in lower case until Go spells them
	h.ServeHTTP(httptest.NewRecorder(), req)
	names := make([]string, 0, len(got))
	for name := range got {
		names = append(names, name)
	}
	slices.Sort(names)
	if want := []string{"Accept-Language", "Sec-Fetch-Mode", "X-Forwarded-For", "X-Request-Id-2"}; !slices.Equal(names, want) {
		t.Errorf("PHP got the headers %v, want %v", names, want)
	}
	if got.Get("X-Forwarded-For") != "10.0.0.1" {
		t.Errorf("X-Forwarded-For is %q", got.Get("X-Forwarded-For"))
	}
}

func BenchmarkCleanHeaders(b *testing.B) {
	h := cleanHeaders(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	req := browserRequest()
	b.ReportAllocs()
	for b.Loop() {
		h.ServeHTTP(nil, req)
	}
}
