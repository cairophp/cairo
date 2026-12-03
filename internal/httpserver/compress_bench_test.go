package httpserver

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// nullWriter is a client that reads nothing: the cost is the server's own.
type nullWriter struct{ h http.Header }

func (w *nullWriter) Header() http.Header         { return w.h }
func (w *nullWriter) WriteHeader(int)             {}
func (w *nullWriter) Write(p []byte) (int, error) { return len(p), nil }

// A JSON answer of 1.4 KB and a page of 24 KB, as PHP answers them: whole,
// with their length. It shows what the handler adds around an encoder, not
// what compression costs a server: the same body again and again keeps the
// encoder's tables warm, and behind PHP they cost 2.5 times this.
func BenchmarkCompress(b *testing.B) {
	bodies := map[string]string{
		"json1k":  `{"item":{"id":5,"name":"item 5","price":"28.50","description":"A sturdy charger in white"},"related":[` + strings.Repeat(`{"id":17,"name":"item 17","price":"72.90"},`, 30) + `{}]}`,
		"html24k": strings.Repeat(`<article class="item card" id="item-17"><h2><a href="/items/17">item 17</a></h2><p class="price">72.90 EGP</p></article>`+"\n", 200),
	}
	for name, body := range bodies {
		next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			h := w.Header()
			h["Content-Type"] = []string{"application/json"}
			h["Content-Length"] = []string{strconv.Itoa(len(body))}
			w.WriteHeader(200)
			_, _ = w.Write([]byte(body))
		})
		c, err := newCompressor(&Compression{Encodings: []string{"zstd", "br", "gzip"}}, 0)
		if err != nil {
			b.Fatal(err)
		}
		for _, accept := range []string{"off", "", "zstd", "gzip", "br"} {
			h := c.handler(next)
			if accept == "off" {
				h = next
			}
			req := get("/", "Accept-Encoding", accept)
			b.Run(name+"/"+accept, func(b *testing.B) {
				b.ReportAllocs()
				b.RunParallel(func(pb *testing.PB) {
					w := &nullWriter{h: http.Header{}}
					for pb.Next() {
						clear(w.h)
						h.ServeHTTP(w, req)
					}
				})
			})
		}
	}
}
