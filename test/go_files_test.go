package test

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fileAsk is a question for testdata/open-basedir/go_files.php, and what
// comes of it: "listening", or the exception and a part of its message.
type fileAsk struct {
	name, how, dir string
	options        map[string]any
	as, said       string
	swap           map[string]string
}

// fileAsks are the questions for each way that Cairo's own API names files:
// f.in is inside the setting and f.out is not.
func fileAsks(f tlsFiles) []fileAsk {
	const refused, unread = "open_basedir restriction in effect", "connection refused"
	in := func(name string) string { return filepath.Join(f.in, name) }
	out := func(name string) string { return filepath.Join(f.out, name) }
	pair := func(cert, key string) map[string]any { return map[string]any{"cert": cert, "key": key} }
	asks := []fileAsk{
		{"a certificate outside", "listen", "", pair(out("client.pem"), in("client-key.pem")), "net tls", "cert: " + refused, nil},
		{"a key outside", "listen", "", pair(in("client.pem"), out("client-key.pem")), "net tls", "key: " + refused, nil},
		{"both inside", "listen", "", pair(in("client.pem"), in("client-key.pem")), "", "", nil},
		{"relative names", "listen", f.in, pair("client.pem", "client-key.pem"), "", "", nil},
	}
	client := func(proto string, tls any) map[string]any {
		return map[string]any{"protos": []string{proto}, "tls": tls}
	}
	proto := in("helloworld.proto")
	for _, how := range []string{"call", "stream"} {
		asks = append(asks,
			fileAsk{"a .proto file outside", how, "", client(out("helloworld.proto"), false), "grpc 13", "protos: " + refused, nil},
			fileAsk{"a certificate outside", how, "", client(proto, pair(out("client.pem"), in("client-key.pem"))), "grpc 14", "cert: " + refused, nil},
			fileAsk{"a key outside", how, "", client(proto, pair(in("client.pem"), out("client-key.pem"))), "grpc 14", "key: " + refused, nil},
			// These come as far as the server that is not there: Go has read
			// their files.
			fileAsk{"all inside", how, "", client(proto, pair(in("client.pem"), in("client-key.pem"))), "grpc 14", unread, nil},
			fileAsk{"relative names", how, f.in, client("helloworld.proto", pair("client.pem", "client-key.pem")), "grpc 14", unread, nil},
			fileAsk{"an authority's file outside", how, "", client(proto, map[string]any{"cafile": out("ca.pem")}), "grpc 14", unread, nil},
			// The link leads to a file that is no .proto file while the
			// client is made, and to the real one when it is used.
			fileAsk{"a link that moved since", how, "", client(in("now/helloworld.proto"), false), "grpc 14", unread,
				map[string]string{"link": in("now"), "from": in("old"), "to": f.in}})
	}
	return asks
}

// The files that Cairo\Net\listen() and Cairo\Grpc\Client name are read as
// PHP reads its own: a relative name from the directory that the code is
// in, and what open_basedir does not list is refused, but for an
// authority's file, as in a stream's TLS options.
func TestTheFilesOfCairosAPIAreReadAsPHPReadsThem(t *testing.T) {
	f := newTLSFiles(t)
	proto, err := os.ReadFile("../examples/greeter/proto/helloworld.proto")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{f.in, f.out} {
		if err := os.WriteFile(filepath.Join(dir, "helloworld.proto"), proto, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := filepath.Join(f.in, "old")
	if err := os.Mkdir(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "helloworld.proto"), []byte("no .proto file"), 0o600); err != nil {
		t.Fatal(err)
	}
	app, ini, _ := confined(t, []string{f.in})
	nobody := freeAddr()
	for _, concurrency := range []string{"fibers", "isolated", "classic"} {
		t.Run(concurrency, func(t *testing.T) {
			s := serveIn(t, app, freeAddr(), []string{"server.php", "--php-ini", ini}, "CAIRO_CONCURRENCY="+concurrency)
			for _, a := range fileAsks(f) {
				q := map[string]any{"how": a.how, "addr": nobody, "options": a.options}
				if a.dir != "" {
					q["dir"] = a.dir
				}
				if a.swap != nil {
					q["swap"] = a.swap
				}
				question, _ := json.Marshal(q)
				body, err := s.fetch("/files?q=" + url.QueryEscape(string(question)))
				if err != nil {
					t.Fatalf("%s, %s: %v", a.how, a.name, err)
				}
				var got struct{ Answer, Thrown, As string }
				decode(t, body, &got)
				if got.As != a.as || !strings.Contains(got.Thrown, a.said) || (a.as == "") != (got.Answer == "listening") {
					t.Errorf("%s, %s: %s, want %q and %q", a.how, a.name, body, a.as, a.said)
				}
			}
		})
	}
}
