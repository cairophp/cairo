package sapi

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// issued is a certificate of the tests with its key, signed by parent or,
// without one, by itself.
type issued struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func issue(t *testing.T, tmpl x509.Certificate, parent *issued) *issued {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl.SerialNumber = big.NewInt(time.Now().UnixNano())
	if tmpl.NotAfter.IsZero() {
		tmpl.NotBefore, tmpl.NotAfter = time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	}
	signer, signerKey := &tmpl, key
	if parent != nil {
		signer, signerKey = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, signer, &key.PublicKey, signerKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &issued{cert, key}
}

func authority(name string) x509.Certificate {
	return x509.Certificate{
		Subject: pkix.Name{CommonName: name}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
}

func server(names ...string) x509.Certificate {
	return x509.Certificate{
		Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
}

// pemFile writes certificates where cafile can name them.
func pemFile(t *testing.T, certs ...*issued) string {
	t.Helper()
	var out []byte
	for _, c := range certs {
		out = append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.cert.Raw})...)
	}
	file := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(file, out, 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// hello is what a test server saw of a client that finished its handshake.
type hello struct {
	name     string // SNI
	protocol string // ALPN
	version  uint16
}

// serveTLS answers handshakes with chain (the server's certificate first) and
// returns its address. Each handshake that the server finished is reported.
func serveTLS(t *testing.T, chain ...*issued) (string, <-chan hello) {
	t.Helper()
	cert := tls.Certificate{PrivateKey: chain[0].key}
	for _, c := range chain {
		cert.Certificate = append(cert.Certificate, c.cert.Raw)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS10, NextProtos: []string{"cairo-test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	seen := make(chan hello, 16)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c *tls.Conn) {
				defer c.Close()
				if c.Handshake() == nil {
					cs := c.ConnectionState()
					seen <- hello{cs.ServerName, cs.NegotiatedProtocol, cs.Version}
				}
			}(c.(*tls.Conn))
		}
	}()
	return ln.Addr().String(), seen
}

// handshake is a client's, as dialTLS makes it for a stream to host.
func handshake(t *testing.T, addr, host string, o tlsOptions) error {
	t.Helper()
	cfg, err := o.config(host)
	if err != nil {
		return err
	}
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", addr, cfg)
	if err != nil {
		return err
	}
	return c.Close()
}

func digest(sum []byte) string { return hex.EncodeToString(sum) }

// Each of verify_peer, verify_peer_name and peer_fingerprint is a check of
// its own, as in ext/openssl: turning one off leaves the others on.
func TestTLSPeerPolicy(t *testing.T) {
	own := issue(t, server("pinned.test"), nil) // signed by itself
	addr, _ := serveTLS(t, own)
	sha1sum, md5sum, sha256sum := sha1.Sum(own.cert.Raw), md5.Sum(own.cert.Raw), sha256.Sum256(own.cert.Raw)
	wrong := strings.Repeat("0", 40)
	unchecked := tlsOptions{}
	pin := func(v any) tlsOptions { return tlsOptions{PeerFingerprint: v} }

	cases := []struct {
		name    string
		o       tlsOptions
		refused string // part of the error; empty for a handshake that succeeds
	}{
		{"defaults", tlsOptions{VerifyPeer: true, VerifyPeerName: true, PeerName: "pinned.test"}, "unknown authority"},
		{"defaults, another name", tlsOptions{VerifyPeer: true, VerifyPeerName: true}, "not other.test"},
		{"nothing checked", unchecked, ""},
		{"the name alone, another one", tlsOptions{VerifyPeerName: true}, "not other.test"},
		{"the name alone", tlsOptions{VerifyPeerName: true, PeerName: "pinned.test"}, ""},
		{"the chain alone", tlsOptions{VerifyPeer: true}, "unknown authority"},
		{"self-signed allowed", tlsOptions{VerifyPeer: true, AllowSelfSigned: true}, ""},
		{"self-signed allowed, another name", tlsOptions{VerifyPeer: true, VerifyPeerName: true, AllowSelfSigned: true}, "not other.test"},
		{"self-signed allowed, its name", tlsOptions{VerifyPeer: true, VerifyPeerName: true, AllowSelfSigned: true, PeerName: "pinned.test"}, ""},
		{"its own authority", tlsOptions{VerifyPeer: true, VerifyPeerName: true, PeerName: "pinned.test", CAFile: pemFile(t, own)}, ""},
		{"pinned by sha1", pin(digest(sha1sum[:])), ""},
		{"pinned in capitals", pin(strings.ToUpper(digest(sha1sum[:]))), ""},
		{"pinned by md5", pin(digest(md5sum[:])), ""},
		{"another certificate pinned", pin(wrong), "peer_fingerprint"},
		{"pinned by algorithm", pin(map[string]any{"sha256": digest(sha256sum[:])}), ""},
		{"one of two digests is another's", pin(map[string]any{"sha256": digest(sha256sum[:]), "sha1": wrong}), "peer_fingerprint"},
		{"a digest of no known length", pin("abcdef"), "peer_fingerprint"},
		{"an algorithm that is not known", pin(map[string]any{"crc32": "00000000"}), "peer_fingerprint"},
		{"a list of digests", pin([]any{digest(sha1sum[:])}), "peer_fingerprint"},
		{"no digest", pin(map[string]any{}), "peer_fingerprint"},
		{"a pin that is no text", pin(false), "peer_fingerprint"},
		{"pinned, and the chain is checked too", tlsOptions{VerifyPeer: true, PeerFingerprint: digest(sha1sum[:])}, "unknown authority"},
		{"an option that Go cannot follow", tlsOptions{Unsupported: "psk_client_cb"}, "psk_client_cb"},
		{"a file name that PHP would not read", tlsOptions{Refused: "local_cert: open_basedir restriction in effect"}, "local_cert: open_basedir"},
		{"a key beside no certificate, which is not read", tlsOptions{LocalPK: filepath.Join(t.TempDir(), "none.pem")}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := handshake(t, addr, "other.test", c.o)
			switch {
			case c.refused == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case c.refused != "" && err == nil:
				t.Fatal("the handshake succeeded")
			case c.refused != "" && !strings.Contains(err.Error(), c.refused):
				t.Fatalf("refused with %q, which does not name %q", err, c.refused)
			}
		})
	}
}

// allow_self_signed excuses the missing authority and nothing else.
func TestTLSSelfSignedMustBeValid(t *testing.T) {
	old := server("pinned.test")
	old.NotBefore, old.NotAfter = time.Now().Add(-2*time.Hour), time.Now().Add(-time.Hour)
	addr, _ := serveTLS(t, issue(t, old, nil))
	err := handshake(t, addr, "pinned.test", tlsOptions{VerifyPeer: true, AllowSelfSigned: true})
	if err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("an expired self-signed certificate: %v", err)
	}
}

// verify_depth counts the certificates above the server's own.
func TestTLSVerifyDepth(t *testing.T) {
	root := issue(t, authority("root"), nil)
	middle := issue(t, authority("middle"), root)
	leaf := issue(t, server("deep.test"), middle)
	addr, _ := serveTLS(t, leaf, middle)
	for depth, ok := range map[int]bool{0: false, 1: false, 2: true, 9: true} {
		o := tlsOptions{VerifyPeer: true, VerifyPeerName: true, CAFile: pemFile(t, root), VerifyDepth: &depth}
		if err := handshake(t, addr, "deep.test", o); (err == nil) != ok {
			t.Errorf("verify_depth %d: %v", depth, err)
		}
	}
}

const tlsAny = 1<<3 | 1<<4 | 1<<5 | 1<<6 | 1 // STREAM_CRYPTO_METHOD_TLS_ANY_CLIENT

func TestTLSVersions(t *testing.T) {
	cases := []struct {
		name   string
		o      tlsOptions
		lo, hi uint16 // 0: refused
	}{
		{"any", tlsOptions{Method: tlsAny}, tls.VersionTLS12, tls.VersionTLS13},
		{"no method", tlsOptions{}, tls.VersionTLS12, tls.VersionTLS13},
		{"tlsv1.0://", tlsOptions{Method: 1<<3 | 1}, tls.VersionTLS10, tls.VersionTLS10},
		{"tlsv1.3://", tlsOptions{Method: 1<<6 | 1}, tls.VersionTLS13, tls.VersionTLS13},
		{"SSLv23", tlsOptions{Method: 1<<3 | 1<<4 | 1<<5 | 1}, tls.VersionTLS12, tls.VersionTLS12},
		{"the two old ones", tlsOptions{Method: 1<<3 | 1<<4 | 1}, tls.VersionTLS10, tls.VersionTLS11},
		{"SSLv3", tlsOptions{Method: 1<<2 | 1}, 0, 0},
		{"a newest version", tlsOptions{Method: tlsAny, MaxProto: 1 << 5}, tls.VersionTLS12, tls.VersionTLS12},
		{"an oldest version", tlsOptions{Method: tlsAny, MinProto: 1 << 6}, tls.VersionTLS13, tls.VersionTLS13},
		{"an old version by name", tlsOptions{Method: tlsAny, MinProto: 1 << 3}, tls.VersionTLS10, tls.VersionTLS13},
		{"oldest above newest", tlsOptions{Method: tlsAny, MinProto: 1 << 6, MaxProto: 1 << 5}, 0, 0},
		{"no version", tlsOptions{Method: tlsAny, MinProto: 3}, 0, 0},
	}
	for _, c := range cases {
		lo, hi, err := c.o.versions()
		if (err != nil) != (c.lo == 0) || lo != c.lo || hi != c.hi {
			t.Errorf("%s: %#x to %#x, %v", c.name, lo, hi, err)
		}
	}
}

// What the server is told: the name (SNI), unless the app turned that off,
// and the protocols of alpn_protocols. The certificate is verified for the
// peer's name either way.
func TestTLSClientHello(t *testing.T) {
	root := issue(t, authority("root"), nil)
	addr, seen := serveTLS(t, issue(t, server("named.test"), root))
	off := false
	base := tlsOptions{VerifyPeer: true, VerifyPeerName: true, CAFile: pemFile(t, root)}
	cases := []struct {
		name string
		with func(*tlsOptions)
		host string
		want hello // version 0: refused
	}{
		{"defaults", func(*tlsOptions) {}, "named.test", hello{"named.test", "", tls.VersionTLS13}},
		{"no SNI", func(o *tlsOptions) { o.SNIEnabled = &off }, "named.test", hello{"", "", tls.VersionTLS13}},
		{"no SNI, another name", func(o *tlsOptions) { o.SNIEnabled = &off }, "other.test", hello{}},
		{"another name for SNI", func(o *tlsOptions) { o.SNIServerName = "front.test" }, "named.test", hello{"front.test", "", tls.VersionTLS13}},
		{"another name for SNI alone", func(o *tlsOptions) { o.SNIServerName = "named.test" }, "other.test", hello{}},
		{"ALPN", func(o *tlsOptions) { o.ALPN = "h2,cairo-test" }, "named.test", hello{"named.test", "cairo-test", tls.VersionTLS13}},
		{"TLS 1.2", func(o *tlsOptions) { o.MaxProto = 1 << 5 }, "named.test", hello{"named.test", "", tls.VersionTLS12}},
	}
	for _, c := range cases {
		o := base
		c.with(&o)
		err := handshake(t, addr, c.host, o)
		if c.want.version == 0 {
			if err == nil {
				t.Errorf("%s: the handshake succeeded", c.name)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := <-seen; got != c.want {
			t.Errorf("%s: the server saw %+v, want %+v", c.name, got, c.want)
		}
	}
}
