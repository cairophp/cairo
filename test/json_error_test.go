package test

import (
	"crypto/x509"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// jsonErrorScript leaves a JSON error (4: a syntax error) and then has
// Cairo connect over TLS and start TLS on a plain socket, with no fiber to
// wait in: what json_last_error() says before and after each.
const jsonErrorScript = `<?php
json_decode('{bad');
$out = [json_last_error()];
$ctx = stream_context_create(['ssl' => ['cafile' => getenv('CAIRO_TEST_CA')]]);
$s = stream_socket_client('tls://' . getenv('CAIRO_TEST_TLS'), $no, $err, 5, STREAM_CLIENT_CONNECT, $ctx);
$out[] = $s === false ? $err : json_last_error();
$s = stream_socket_client('tcp://' . getenv('CAIRO_TEST_STARTTLS'), $no, $err, 5, STREAM_CLIENT_CONNECT, $ctx);
fgets($s);
fwrite($s, "STARTTLS\r\n");
fgets($s);
$out[] = stream_socket_enable_crypto($s, true, STREAM_CRYPTO_METHOD_TLS_CLIENT) === true ? json_last_error() : 'no TLS';
echo implode(' ', $out);
`

// json_last_error() tells of the app's own last call. Where no fiber waits
// for it, Go is asked for the TLS of a stream in JSON, which C encodes: the
// code reads afterwards the error that it read before. A script of cairo php
// waits with its thread for the connect and for the handshake that
// stream_socket_enable_crypto() asks for, and a classic request for the
// latter (its tls:// stream is ext/openssl's).
func TestTLSOnTheStackLeavesTheJSONError(t *testing.T) {
	ca := newTestCA(t)
	cert, _, _ := ca.leaf(t, "json", x509.ExtKeyUsageServerAuth, net.ParseIP("127.0.0.1"))
	tlsAddr, _ := echoTLSServer(t, cert)
	plainAddr, _ := startTLSServer(t, cert, 0)
	site := t.TempDir()
	script := filepath.Join(site, "index.php")
	if err := os.WriteFile(script, []byte(jsonErrorScript), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"CAIRO_TEST_CA=" + filepath.Join(ca.dir, "ca.pem"), "CAIRO_TEST_TLS=" + tlsAddr, "CAIRO_TEST_STARTTLS=" + plainAddr}
	const want = "4 4 4"

	cli := exec.Command(cairoBin, "php", "-n", script)
	cli.Env = append(os.Environ(), env...)
	if out, err := cli.CombinedOutput(); err != nil || string(out) != want {
		t.Errorf("a script: json_last_error() at first, after a TLS connect and after TLS was started: %q, %v; want %q", out, err, want)
	}

	addr := freeAddr()
	base := startScripts(t, addr, []string{site, "--listen", addr, "--threads", "1", "--timeout", "10s"}, env)
	// Twice: the second request is the thread's second PHP request.
	for range 2 {
		if _, got := classicGet(t, http.DefaultClient, base+"/index.php"); got != want {
			t.Errorf("a classic request: the same three: %q, want %q", got, want)
		}
	}
}

// The same for what crosses to Go in a call: an object is sent as JSON
// text and a value that Go wrote as JSON is decoded, and neither is a call
// of the app's. Also where that fails: the failure is the call's own
// exception, and no JSON error of the app's.
func TestACallIntoGoLeavesTheJSONError(t *testing.T) {
	needsNative(t)
	const refused = `new class implements JsonSerializable { public function jsonSerialize(): mixed { return "\xff"; } }`
	for _, c := range []struct{ name, script, want string }{
		{"an object is sent", `json_decode('{bad'); Cairo\Native::call('probe.echo', ['o' => new ArrayObject([1, 2])]);`, "4"},
		{"an object is sent from a fiber", `json_decode('{bad'); Cairo\Native::call('probe.echo_later', ['o' => new ArrayObject([1, 2])]);`, "4"},
		{"an object that JSON refuses", `try { Cairo\Native::call('probe.echo', ['o' => ` + refused + `]); } catch (ValueError) { echo 'refused '; }`, "refused 0"},
		// 08: a value in JSON; 4 bytes; "{bad".
		{"JSON from Go that does not parse", `try { Cairo\Native::call('probe.raw', ['hex' => '08040000007b626164']); } catch (Cairo\NativeException) { echo 'malformed '; }`, "malformed 0"},
	} {
		out, err := exec.Command(cairoBin, "php", "-n", "-r", c.script+` echo json_last_error();`).CombinedOutput()
		if got := strings.TrimSpace(string(out)); err != nil || got != c.want {
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}
