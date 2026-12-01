package httpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTheClientsEncodingIsPicked(t *testing.T) {
	each, once := []encoding{encZstd, encGzip}, onceOrder
	for _, tc := range []struct {
		header string
		order  []encoding
		want   encoding
	}{
		{"", each, encNone},
		{"gzip", each, encGzip},
		{"GZIP", each, encGzip},
		{"gzip, deflate, br, zstd", each, encZstd},
		{"gzip, deflate, br, zstd", once, encBr},
		{"gzip, deflate, br", each, encGzip},
		{"br", each, encNone}, // Brotli is not made for one request
		{"deflate", each, encNone},
		{"identity", each, encNone},
		{"*", each, encZstd},
		{"*;q=0", each, encNone},
		{"*;q=0, gzip", each, encGzip},
		{"zstd;q=0, *", each, encGzip},
		{"gzip;q=1.0, zstd;q=0.5", each, encGzip}, // the client's weights before the server's order
		{"gzip;q=0.8, zstd;q=0.8", each, encZstd},
		{"gzip ; q=0.001", each, encGzip},
		{"gzip;q=0", each, encNone},
		{"gzip;q=0.000", each, encNone},
		{"gzip;q=abc", each, encNone},
		{"gzip;q=1.5", each, encNone},
		{"gzip;q=0.1234", each, encNone},
		{"gzip;q=", each, encNone},
		{"gzip;level=9", each, encNone},
		{",, ,gzip,", each, encGzip},
		{"xgzip, gzipx", each, encNone},
	} {
		if got := parseAccept([]string{tc.header}).pick(tc.order); got != tc.want {
			t.Errorf("Accept-Encoding %q: picked %d, want %d", tc.header, got, tc.want)
		}
	}
	if got := parseAccept([]string{"deflate", "zstd"}).pick(each); got != encZstd {
		t.Errorf("two header lines: picked %d", got)
	}
}

func TestParseAcceptAllocatesNothing(t *testing.T) {
	values := []string{"gzip, deflate, br;q=0.9, zstd"}
	if n := testing.AllocsPerRun(100, func() { parseAccept(values).pick(onceOrder) }); n != 0 {
		t.Errorf("%v allocations", n)
	}
}

// The ETag of a compressed answer carries the encoding's name, and PHP knows
// its ETag without: a validator comes back to it as PHP made it.
func TestETagsGoBackAsPHPMadeThem(t *testing.T) {
	for _, tc := range []struct{ accept, sent, want string }{
		{"zstd", `"abc-zstd"`, `"abc"`},
		{"zstd, br, gzip", `"a-gzip", W/"b", "c-br"`, `"a", W/"b", "c"`},
		{"zstd", `"abc-gzip"`, `"abc-gzip"`}, // not an encoding this client takes: the app's own
		{"", `"abc-zstd"`, `"abc-zstd"`},
		{"zstd", `"abc"`, `"abc"`},
		{"zstd", `"-zstd-zstd"`, `"-zstd"`},
	} {
		h := http.Header{"If-None-Match": {tc.sent}, "If-Match": {tc.sent}}
		restoreETags(h, parseAccept([]string{tc.accept}))
		if got := h.Get("If-None-Match"); got != tc.want || h.Get("If-Match") != tc.want {
			t.Errorf("%s with Accept-Encoding %q: PHP sees %s and %s, want %s", tc.sent, tc.accept, got, h.Get("If-Match"), tc.want)
		}
	}
}

func TestWhatIsNeverCompressed(t *testing.T) {
	for _, tc := range []struct {
		method, header, value string
		want                  bool
	}{
		{"GET", "", "", true},
		{"POST", "", "", true},
		{"HEAD", "", "", true},
		{"GET", "Range", "bytes=0-9", false},
		{"GET", "Upgrade", "websocket", false},
	} {
		req := httptest.NewRequest(tc.method, "/", nil)
		if tc.header != "" {
			req.Header.Set(tc.header, tc.value)
		}
		if got := transformable(req); got != tc.want {
			t.Errorf("%s %s: %v", tc.method, tc.header, got)
		}
	}
}
