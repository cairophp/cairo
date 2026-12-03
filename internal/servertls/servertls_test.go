package servertls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"log/slog"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	for _, c := range []struct {
		name string
		decl Declaration
		want string // part of the error, "" for none
	}{
		{"files", Declaration{Cert: "c.pem", Key: "k.pem"}, ""},
		{"no key", Declaration{Cert: "c.pem"}, "a key file"},
		{"nothing", Declaration{}, "a certificate file"},
		{"domains", Declaration{Domains: []string{"example.com", "WWW.Example.com"}, CacheDir: "/var/certs"}, ""},
		{"no cache", Declaration{Domains: []string{"example.com"}}, "directory to keep"},
		{"wildcard", Declaration{Domains: []string{"*.example.com"}, CacheDir: "/c"}, "not a domain name"},
		{"address", Declaration{Domains: []string{"203.0.113.7"}, CacheDir: "/c"}, "not a domain name"},
		{"one label", Declaration{Domains: []string{"localhost"}, CacheDir: "/c"}, "not a domain name"},
		{"path in it", Declaration{Domains: []string{"example.com/x"}, CacheDir: "/c"}, "not a domain name"},
		{"too many", Declaration{Domains: make([]string, maxDomains+1), CacheDir: "/c"}, "at most"},
		{"plain directory", Declaration{Domains: []string{"example.com"}, CacheDir: "/c", Directory: "http://ca.test/dir"}, "https://"},
		{"other authority", Declaration{Domains: []string{"example.com"}, CacheDir: "/c", Directory: "https://ca.test/dir"}, ""},
	} {
		err := c.decl.Validate()
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: error %v, want one with %q", c.name, err, c.want)
		}
	}
}

// Serves is what the server has a certificate for: the names of the
// certificate in use (a wildcard covers one label), or the declared domains.
func TestServes(t *testing.T) {
	dir := t.TempDir()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"app.test", "*.wild.test"},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	cert, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	_ = os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	_ = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600)

	files, err := New(Declaration{Cert: cert, Key: keyFile}, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	auto, err := New(Declaration{Domains: []string{"app.test"}, CacheDir: dir}, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		tls   *TLS
		host  string
		serve bool
	}{
		{files, "app.test", true},
		{files, "APP.test", true},
		{files, "x.wild.test", true},
		{files, "a.x.wild.test", false},
		{files, "127.0.0.1", true},
		{files, "other.test", false},
		{auto, "app.test", true},
		{auto, "App.Test", true},
		{auto, "other.test", false},
		{&TLS{}, "app.test", false},
	} {
		if got := c.tls.Serves(c.host); got != c.serve {
			t.Errorf("Serves(%q) = %v, want %v", c.host, got, c.serve)
		}
	}
}
