package test

import (
	"crypto/x509"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// netDialScript connects to $ADDR with Cairo\Net\dial('tls', ...) and the
// options of $SSL, sends ECHO and prints the answer or the error.
const netDialScript = `
try {
    $conn = Cairo\Net\dial('tls', getenv('ADDR'), json_decode(getenv('SSL'), true) + ['timeout' => 5]);
    $conn->write("ECHO hello\n");
    echo trim((string) $conn->readLine());
} catch (Cairo\Net\NetException $e) {
    echo 'error: ', $e->getMessage();
}
`

// Cairo\Net\dial() checks a TLS server with the authorities that php.ini
// names (openssl.cafile, openssl.capath) where its options name none, as a
// stream of PHP's does: an app that trusts a CA of its own trusts it for
// both, and no other.
func TestNetDialTakesTheAuthoritiesOfPHPIni(t *testing.T) {
	if !hasOpenSSL() {
		t.Skip("the binary's PHP has no ext/openssl, so no openssl.cafile")
	}
	ca, other := newTestCA(t), newTestCA(t)
	cert, _, _ := ca.leaf(t, "server", x509.ExtKeyUsageServerAuth, net.ParseIP("127.0.0.1"))
	addr, _ := echoTLSServer(t, cert)
	caFile, otherFile := filepath.Join(ca.dir, "ca.pem"), filepath.Join(other.dir, "ca.pem")
	for _, c := range []struct {
		name string
		ssl  map[string]any
		ini  []string
		want string // the answer, or part of the error
	}{
		{"the authority of openssl.cafile", map[string]any{}, []string{"openssl.cafile=" + caFile}, "secure:hello"},
		{"the authorities of openssl.capath", map[string]any{}, []string{"openssl.capath=" + ca.dir}, "secure:hello"},
		{"another authority in openssl.cafile", map[string]any{}, []string{"openssl.cafile=" + otherFile}, "error:"},
		{"the option's cafile before php.ini's", map[string]any{"cafile": caFile}, []string{"openssl.cafile=" + otherFile}, "secure:hello"},
		{"the option's cafile, also when it is another", map[string]any{"cafile": otherFile}, []string{"openssl.cafile=" + caFile}, "error:"},
		{"no authority named", map[string]any{}, nil, "error:"},
	} {
		options, err := json.Marshal(c.ssl)
		if err != nil {
			t.Fatal(err)
		}
		args := []string{"php", "-n"}
		for _, setting := range c.ini {
			args = append(args, "-d", setting)
		}
		cmd := exec.Command(cairoBin, append(args, "-r", netDialScript)...)
		cmd.Env = append(os.Environ(), "SSL="+string(options), "ADDR="+addr)
		out, _ := cmd.CombinedOutput()
		if got := strings.TrimSpace(string(out)); !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: %s; want %q", c.name, got, c.want)
		}
	}
}
