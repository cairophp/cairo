package test

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tlsFiles is what the tests of a TLS client's file names have: a server
// that says whose certificate it was shown, and an authority's file with a
// client's certificate and key twice, in a folder that the setting does not
// list (out) and in one that it lists (in).
type tlsFiles struct {
	addr, in, out string
}

func newTLSFiles(t *testing.T) tlsFiles {
	t.Helper()
	ca := newTestCA(t)
	server, _, _ := ca.leaf(t, "server", x509.ExtKeyUsageServerAuth, net.ParseIP("127.0.0.1"))
	ca.leaf(t, "client", x509.ExtKeyUsageClientAuth)
	f := tlsFiles{in: t.TempDir(), out: ca.dir}
	for _, name := range []string{"ca.pem", "client.pem", "client-key.pem"} {
		data, err := os.ReadFile(filepath.Join(f.out, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.in, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca.cert)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{server}, ClientCAs: pool, ClientAuth: tls.VerifyClientCertIfGiven,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go greetAll(ln)
	f.addr = ln.Addr().String()
	return f
}

// greetAll tells each client of ln whose certificate it showed, until ln is
// closed.
func greetAll(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func(conn *tls.Conn) {
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
			if conn.Handshake() != nil {
				return
			}
			who := "nobody"
			if certs := conn.ConnectionState().PeerCertificates; len(certs) > 0 {
				who = certs[0].Subject.CommonName
			}
			fmt.Fprintf(conn, "hello %s\n", who)
		}(conn.(*tls.Conn))
	}
}

// tlsAsk is a question for testdata/open-basedir/tls.php, and its answer:
// the server's line, or what PHP says of a client that must not connect.
type tlsAsk struct {
	name       string
	q          map[string]string
	line, said string
}

// asks are the questions, for each way that PHP code connects a TLS client.
func (f tlsFiles) asks() []tlsAsk {
	const refused, greeted = "open_basedir restriction in effect", "hello client\n"
	in := func(name string) string { return filepath.Join(f.in, name) }
	out := func(name string) string { return filepath.Join(f.out, name) }
	var asks []tlsAsk
	ask := func(how, name, line, said string, pairs ...string) {
		q := map[string]string{"how": how, "addr": f.addr}
		for i := 0; i < len(pairs); i += 2 {
			q[pairs[i]] = pairs[i+1]
		}
		asks = append(asks, tlsAsk{how + ", " + name, q, line, said})
	}
	for _, how := range []string{"stream", "starttls", "net"} {
		ask(how, "a certificate outside", "", refused, "cafile", in("ca.pem"), "local_cert", out("client.pem"), "local_pk", in("client-key.pem"))
		ask(how, "a key outside", "", refused, "cafile", in("ca.pem"), "local_cert", in("client.pem"), "local_pk", out("client-key.pem"))
		ask(how, "both inside", greeted, "", "cafile", in("ca.pem"), "local_cert", in("client.pem"), "local_pk", in("client-key.pem"))
		ask(how, "relative names", greeted, "", "dir", f.in, "cafile", "ca.pem", "local_cert", "client.pem", "local_pk", "client-key.pem")
		ask(how, "an authority's file outside", "hello nobody\n", "", "cafile", out("ca.pem"))
	}
	ask("net", "a certificate named by an object", "", "must be a string",
		"object", "1", "cafile", in("ca.pem"), "local_cert", out("client.pem"), "local_pk", in("client-key.pem"))
	return asks
}

// check fails unless raw is the answer that a asks for. Cairo\Net\dial()
// throws what a stream warns of.
func (a tlsAsk) check(t *testing.T, raw string) {
	t.Helper()
	var got struct {
		Answer       *string
		Heard        []string
		Thrown, Kind string
	}
	decode(t, raw, &got)
	if a.line != "" {
		if got.Answer == nil || *got.Answer != a.line {
			t.Errorf("%s: %s, want the server's %q", a.name, raw, a.line)
		}
		return
	}
	said := strings.Join(got.Heard, "\n") + got.Thrown
	if got.Answer != nil || !strings.Contains(said, a.said) || (got.Kind == "tls") != (a.q["how"] == "net") {
		t.Errorf("%s: %s, want no connection, and %q said", a.name, raw, a.said)
	}
}

// A TLS client's file names are read as PHP reads them, in every mode and
// whichever side does the TLS: a certificate and its key from inside
// open_basedir alone, an authority's file from anywhere, and a relative
// name from the directory that the code is in. The server works in the
// app's directory, where its code may come back to.
func TestATLSClientsFilesAreReadAsPHPReadsThem(t *testing.T) {
	f := newTLSFiles(t)
	app, ini, _ := confined(t, []string{f.in})
	for _, concurrency := range []string{"fibers", "isolated", "classic"} {
		t.Run(concurrency, func(t *testing.T) {
			s := serveIn(t, app, freeAddr(), []string{"server.php", "--php-ini", ini}, "CAIRO_CONCURRENCY="+concurrency)
			for _, a := range f.asks() {
				question, _ := json.Marshal(a.q)
				body, err := s.fetch("/tls?q=" + url.QueryEscape(string(question)))
				if err != nil {
					t.Fatalf("%s: %v", a.name, err)
				}
				a.check(t, body)
			}
		})
	}
}

// And in a script of `cairo php`.
func TestAScriptsTLSClientReadsItsFilesAsPHPReadsThem(t *testing.T) {
	f := newTLSFiles(t)
	app, ini, _ := confined(t, []string{f.in})
	for _, a := range f.asks() {
		question, _ := json.Marshal(a.q)
		cmd := exec.Command(cairoBin, "php", "-c", ini, "tls-cli.php", string(question))
		cmd.Dir = app
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", a.name, err, out)
		}
		a.check(t, string(out))
	}
}
