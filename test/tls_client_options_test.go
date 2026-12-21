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

// tlsClientScript connects to $ADDR over TLS with the "ssl" options of $SSL,
// sends ECHO and prints the answer or the error. With $LATE, as Predis does:
// a plain connection first, the options set on the stream, then
// stream_socket_enable_crypto().
const tlsClientScript = `
$ssl = json_decode(getenv('SSL'), true);
$addr = getenv('ADDR');
if (getenv('LATE')) {
    $s = stream_socket_client("tcp://$addr", $no, $err, 5);
    stream_context_set_options($s, ['ssl' => $ssl]);
    $ok = @stream_socket_enable_crypto($s, true, STREAM_CRYPTO_METHOD_TLS_CLIENT);
} else {
    $s = @stream_socket_client("tls://$addr", $no, $err, 5, STREAM_CLIENT_CONNECT, stream_context_create(['ssl' => $ssl]));
    $ok = $s !== false;
}
if (!$ok) {
    echo 'error: ', error_get_last()['message'] ?? $err;
    exit;
}
fwrite($s, "ECHO hello\n");
echo trim(fgets($s));
`

// crypto_type, which Predis sets beside the method it passes to
// stream_socket_enable_crypto(), is no option of ext/openssl's and has no
// effect, and the authorities that php.ini names (openssl.cafile,
// openssl.capath) are the ones a context that names none checks the server
// with, as with ext/openssl. The chain is checked either way.
func TestTLSClientOptionsAsExtOpenSSL(t *testing.T) {
	if !hasOpenSSL() {
		t.Skip("the binary's PHP has no ext/openssl, so no openssl.cafile")
	}
	ca, other := newTestCA(t), newTestCA(t)
	cert, _, _ := ca.leaf(t, "server", x509.ExtKeyUsageServerAuth, net.ParseIP("127.0.0.1"))
	addr, _ := echoTLSServer(t, cert)
	caFile, otherFile := filepath.Join(ca.dir, "ca.pem"), filepath.Join(other.dir, "ca.pem")
	const tlsClient = 121 // STREAM_CRYPTO_METHOD_TLS_CLIENT

	cases := []struct {
		name string
		ssl  map[string]any
		ini  []string
		want string // the answer, or part of the error
	}{
		{"crypto_type with the context's authority", map[string]any{"cafile": caFile, "crypto_type": tlsClient}, nil, "secure:hello"},
		{"the authority of openssl.cafile", map[string]any{}, []string{"openssl.cafile=" + caFile}, "secure:hello"},
		{"the authorities of openssl.capath", map[string]any{}, []string{"openssl.capath=" + ca.dir}, "secure:hello"},
		{"crypto_type and openssl.cafile", map[string]any{"crypto_type": tlsClient}, []string{"openssl.cafile=" + caFile}, "secure:hello"},
		{"another authority in openssl.cafile", map[string]any{}, []string{"openssl.cafile=" + otherFile}, "error:"},
		{"the context's cafile before php.ini's", map[string]any{"cafile": caFile}, []string{"openssl.cafile=" + otherFile}, "secure:hello"},
		{"the context's cafile, also when it is another", map[string]any{"cafile": otherFile}, []string{"openssl.cafile=" + caFile}, "error:"},
		{"crypto_type checks the chain still", map[string]any{"crypto_type": tlsClient}, nil, "error:"},
	}
	for _, c := range cases {
		for _, late := range []string{"", "1"} {
			options, err := json.Marshal(c.ssl)
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"php", "-n"}
			for _, setting := range c.ini {
				args = append(args, "-d", setting)
			}
			cmd := exec.Command(cairoBin, append(args, "-r", tlsClientScript)...)
			cmd.Env = append(os.Environ(), "SSL="+string(options), "ADDR="+addr, "LATE="+late)
			out, _ := cmd.CombinedOutput()
			if got := strings.TrimSpace(string(out)); !strings.HasPrefix(got, c.want) {
				t.Errorf("%s (late %q): %s; want %q", c.name, late, got, c.want)
			}
		}
	}
}
