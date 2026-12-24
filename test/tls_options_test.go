package test

import (
	"bufio"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// echoTLSServer answers "ECHO x" with "secure:x" over TLS, and reports the
// version and the protocol (ALPN) of each handshake.
func echoTLSServer(t *testing.T, cert tls.Certificate) (string, <-chan tls.ConnectionState) {
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12, NextProtos: []string{"cairo-test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	states := make(chan tls.ConnectionState, 100)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c *tls.Conn) {
				defer c.Close()
				if c.Handshake() != nil {
					return
				}
				states <- c.ConnectionState()
				if line, err := bufio.NewReader(c).ReadString('\n'); err == nil {
					fmt.Fprintf(c, "secure:%s\r\n", strings.TrimPrefix(strings.TrimSpace(line), "ECHO "))
				}
			}(c.(*tls.Conn))
		}
	}()
	return ln.Addr().String(), states
}

type tlsOptionsResult struct {
	Echo    string `json:"echo"`
	Error   string `json:"error"`
	Subject string `json:"subject"`
	Chain   int    `json:"chain"`
}

// tlsWith has PHP connect to addr with the context's "ssl" options. A mode
// is a switch of the route, or one with its value ("scheme=ssl").
func tlsWith(t *testing.T, addr string, ssl map[string]any, mode ...string) tlsOptionsResult {
	t.Helper()
	options, err := json.Marshal(ssl)
	if err != nil {
		t.Fatal(err)
	}
	q := url.Values{"addr": {addr}, "ssl": {string(options)}}
	for _, m := range mode {
		name, value, found := strings.Cut(m, "=")
		if !found {
			value = "1"
		}
		q.Set(name, value)
	}
	raw := get(t, "/tls-options?"+q.Encode())
	var out tlsOptionsResult
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return out
}

func hexOf(sum []byte) string { return hex.EncodeToString(sum) }

// hasOpenSSL says whether the binary's PHP has ext/openssl.
func hasOpenSSL() bool {
	return exec.Command(cairoBin, "php", "-r", `exit(extension_loaded("openssl") ? 0 : 1);`).Run() == nil
}

// A pinned certificate is compared with the server's whatever else is
// turned off, the name is checked unless that is turned off too, and an
// option that Go's TLS cannot follow fails the connection: none of them is
// dropped without a word.
func TestTLSOptionsAreFollowed(t *testing.T) {
	ca := newTestCA(t)
	cert, _, _ := ca.leaf(t, "pinned", x509.ExtKeyUsageServerAuth) // no name that 127.0.0.1 matches
	addr, states := echoTLSServer(t, cert)
	sha1sum, sha256sum := sha1.Sum(cert.Certificate[0]), sha256.Sum256(cert.Certificate[0])
	wrong := strings.Repeat("0", 40)
	off := func(more map[string]any) map[string]any {
		ssl := map[string]any{"verify_peer": false, "verify_peer_name": false}
		for k, v := range more {
			ssl[k] = v
		}
		return ssl
	}

	cases := []struct {
		name    string
		ssl     map[string]any
		refused string // part of the error; empty for a connection that works
	}{
		{"nothing checked", off(nil), ""},
		{"pinned", off(map[string]any{"peer_fingerprint": hexOf(sha1sum[:])}), ""},
		{"another certificate pinned", off(map[string]any{"peer_fingerprint": wrong}), "peer_fingerprint"},
		{"pinned by algorithm", off(map[string]any{"peer_fingerprint": map[string]any{"sha256": hexOf(sha256sum[:])}}), ""},
		{"one of two is another's", off(map[string]any{"peer_fingerprint": map[string]any{"sha256": hexOf(sha256sum[:]), "sha1": wrong}}), "peer_fingerprint"},
		{"a pin that is no digest", off(map[string]any{"peer_fingerprint": 7}), "peer_fingerprint"},
		{"the name, with the chain unchecked", map[string]any{"verify_peer": false}, "127.0.0.1"},
		{"an unknown option", off(map[string]any{"verify_peers": true}), "verify_peers"},
		{"an unknown option that is null", off(map[string]any{"verify_peers": nil}), ""},
		{"a preshared key", off(map[string]any{"psk_client_cb": "strlen"}), "psk_client_cb"},
		{"a security level that Go does not promise", off(map[string]any{"security_level": 3}), "security_level"},
		{"options of no effect on Go's handshake", off(map[string]any{"ciphers": "HIGH", "security_level": 1, "disable_compression": true, "no_ticket": true}), ""},
	}
	for _, c := range cases {
		for _, mode := range []string{"", "starttls"} {
			at := addr
			if mode != "" {
				at, _ = startTLSServer(t, cert, 0)
			}
			got := tlsWith(t, at, c.ssl, strings.Fields(mode)...)
			switch {
			case c.refused == "" && got.Echo != "secure:hello":
				t.Errorf("%s %s: %+v", c.name, mode, got)
			case c.refused != "" && (got.Echo != "" || !strings.Contains(got.Error, c.refused)):
				t.Errorf("%s %s: %+v, want an error that names %q", c.name, mode, got, c.refused)
			}
		}
	}
	for len(states) > 0 {
		<-states
	}

	// A pin written in the code is a value that PHP shares and does not
	// count: it is read as it is, and checked.
	for _, form := range []string{"pin-string", "pin-array"} {
		if got := tlsWith(t, addr, off(nil), form); got.Echo != "" || !strings.Contains(got.Error, "peer_fingerprint") {
			t.Errorf("%s: %+v, want an error that names peer_fingerprint", form, got)
		}
	}

	// Outside a fiber the thread waits for Go, with the same options.
	at, _ := startTLSServer(t, cert, 0)
	if got := tlsWith(t, at, off(map[string]any{"peer_fingerprint": wrong}), "starttls", "offload"); got.Echo != "" || !strings.Contains(got.Error, "peer_fingerprint") {
		t.Errorf("on an offload thread: %+v", got)
	}

	// The versions and the protocols that the server is offered.
	trusted := map[string]any{"cafile": filepath.Join(ca.dir, "ca.pem"), "verify_peer_name": false}
	versions := []struct {
		name string
		with map[string]any
		want uint16
	}{
		{"any", nil, tls.VersionTLS13},
		{"max_proto_version", map[string]any{"max_proto_version": 1 << 5}, tls.VersionTLS12},
		{"crypto_method", map[string]any{"crypto_method": 1<<5 | 1}, tls.VersionTLS12},
	}
	for _, v := range versions {
		ssl := map[string]any{"alpn_protocols": "h2,cairo-test"}
		for k, val := range trusted {
			ssl[k] = val
		}
		for k, val := range v.with {
			ssl[k] = val
		}
		if got := tlsWith(t, addr, ssl); got.Echo != "secure:hello" {
			t.Fatalf("%s: %+v", v.name, got)
		}
		if cs := <-states; cs.Version != v.want || cs.NegotiatedProtocol != "cairo-test" {
			t.Errorf("%s: TLS %#x with protocol %q", v.name, cs.Version, cs.NegotiatedProtocol)
		}
	}
}

// capture_peer_cert gives PHP the certificate that Go verified.
func TestTLSPeerCertificateIsCaptured(t *testing.T) {
	ca := newTestCA(t)
	cert, _, _ := ca.leaf(t, "captured", x509.ExtKeyUsageServerAuth, net.ParseIP("127.0.0.1"))
	ssl := map[string]any{"cafile": filepath.Join(ca.dir, "ca.pem"), "capture_peer_cert": true, "capture_peer_cert_chain": true}
	if !hasOpenSSL() {
		// The certificates are ext/openssl's objects: without it the option
		// cannot be followed.
		addr, _ := echoTLSServer(t, cert)
		if got := tlsWith(t, addr, ssl); !strings.Contains(got.Error, "capture_peer_cert") {
			t.Fatalf("without ext/openssl: %+v", got)
		}
		return
	}
	for _, mode := range []string{"", "starttls"} {
		addr, _ := echoTLSServer(t, cert)
		if mode != "" {
			addr, _ = startTLSServer(t, cert, 0)
		}
		if got := tlsWith(t, addr, ssl, strings.Fields(mode)...); got.Echo != "secure:hello" || got.Subject != "captured" || got.Chain != 1 {
			t.Errorf("%s: %+v", mode, got)
		}
	}
}

// A TLS server that PHP opens in a fiber speaks TLS. Go's TLS for PHP's
// streams is a client's, so the server is ext/openssl's, and a PHP without
// it refuses to open one.
func TestTLSServerSocketSpeaksTLS(t *testing.T) {
	ca := newTestCA(t)
	_, certFile, keyFile := ca.leaf(t, "served", x509.ExtKeyUsageServerAuth, net.ParseIP("127.0.0.1"))
	pair := filepath.Join(ca.dir, "pair.pem")
	certPEM, _ := os.ReadFile(certFile)
	keyPEM, _ := os.ReadFile(keyFile)
	if err := os.WriteFile(pair, append(certPEM, keyPEM...), 0o600); err != nil {
		t.Fatal(err)
	}
	addr := freeAddr()
	served := make(chan string, 1)
	go func() {
		resp, err := http.Get("http://" + httpAddr + "/tls-server?" + url.Values{"addr": {addr}, "cert": {pair}}.Encode())
		if err != nil {
			served <- err.Error()
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		served <- string(body)
	}()

	if !hasOpenSSL() {
		if raw := <-served; !strings.Contains(raw, "openssl") {
			t.Fatalf("without ext/openssl: %s", raw)
		}
		return
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca.cert)
	var conn *tls.Conn
	var err error
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var raw net.Conn
		if raw, err = net.Dial("tcp", addr); err == nil {
			conn = tls.Client(raw, &tls.Config{RootCAs: pool, ServerName: "127.0.0.1"})
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("PHP's server did not listen: %v (%s)", err, <-served)
		}
	}
	defer conn.Close()
	// The fiber waits for the client's handshake, not its thread, which is
	// the server's only one.
	get(t, "/sleep?seconds=0")
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if err := conn.Handshake(); err != nil {
		t.Fatalf("the server does not speak TLS: %v", err)
	}
	fmt.Fprint(conn, "hello\n")
	if line, _ := bufio.NewReader(conn).ReadString('\n'); line != "secure:hello\n" {
		t.Fatalf("got %q", line)
	}
	if raw := <-served; !strings.Contains(raw, `"line":"hello"`) {
		t.Fatalf("the route answered %s", raw)
	}
}
