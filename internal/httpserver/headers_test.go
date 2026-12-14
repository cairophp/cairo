package httpserver

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/cairophp/cairo/internal/wire"
)

// PHP gets the headers whose names are letters, digits and "-", and
// neither Proxy nor a Host field: no other name can take the place of one
// that a proxy or Go set.
func TestHeadersThatReachPHP(t *testing.T) {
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
	var got http.Header
	if err := wire.Unmarshal(appendHeaders(nil, req.Header), &got); err != nil {
		t.Fatal(err)
	}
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

// A request with more headers than anyone sends has them sorted all the
// same, and each once.
func TestManyHeadersReachPHPSorted(t *testing.T) {
	h := http.Header{}
	for i := range 2000 {
		h[fmt.Sprintf("X-Field-%04d", i)] = []string{"v"}
	}
	b := appendHeaders(nil, h)
	var got http.Header
	if err := wire.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(h) {
		t.Fatalf("PHP got %d of %d headers", len(got), len(h))
	}
	last := -1
	for i := range 2000 {
		at := bytes.Index(b, []byte(fmt.Sprintf("X-Field-%04d", i)))
		if at <= last {
			t.Fatalf("header %d is not after header %d", i, i-1)
		}
		last = at
	}
}

func BenchmarkAppendHeaders(b *testing.B) {
	req := browserRequest()
	buf := make([]byte, 0, 4096)
	b.ReportAllocs()
	for b.Loop() {
		buf = appendHeaders(buf[:0], req.Header)
	}
}
