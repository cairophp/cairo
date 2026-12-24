package test

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// hookBytesCases is what PHP's hooked functions ask Go for, with a byte that
// is no UTF-8 in each text of it: the directory of the certificates, the
// passphrase of the client's key, a name of the peer and a host name. One
// line a case, with what became of it.
const hookBytesCases = `<?php
function cairo_test_bytes(): string
{
    $addr = getenv('CAIRO_TEST_TLS');
    $dir = getenv('CAIRO_TEST_DIR');
    $ssl = ['cafile' => "$dir/ca.pem", 'local_cert' => "$dir/client.pem", 'passphrase' => getenv('CAIRO_TEST_PASS')];
    // A label too long for a name: no resolver asks anybody for it.
    $host = "b\xe4d" . str_repeat('x', 64) . '.invalid';
    $echo = function ($s): string {
        if (!is_resource($s)) {
            return 'refused';
        }
        fwrite($s, "ECHO x\n");
        return trim((string) fgets($s));
    };
    $tls = fn (array $ssl, string $to): string => $echo(
        @stream_socket_client("tls://$to", $no, $err, 5, STREAM_CLIENT_CONNECT, stream_context_create(['ssl' => $ssl]))
    );
    $cases = [
        'connect' => fn () => $tls($ssl, $addr),
        'starttls' => function () use ($ssl, $addr, $echo) {
            $s = stream_socket_client("tcp://$addr", $no, $err, 5);
            stream_context_set_options($s, ['ssl' => $ssl]);
            return @stream_socket_enable_crypto($s, true, STREAM_CRYPTO_METHOD_TLS_CLIENT) === true ? $echo($s) : 'refused';
        },
        'another passphrase' => fn () => $tls(['passphrase' => 'pass'] + $ssl, $addr),
        'a name of the peer' => fn () => $tls(['peer_name' => "loc\xe4lhost"] + $ssl, $addr),
        'a pin that is no digest' => fn () => $tls(['peer_fingerprint' => ['sha256' => fopen('php://memory', 'r')]] + $ssl, $addr),
        'a host' => fn () => $echo(@stream_socket_client("tcp://$host:80", $no, $err, 2)),
        'a host over TLS' => fn () => $tls($ssl, "$host:443"),
        'gethostbyname' => fn () => gethostbyname($host) === $host ? 'the name' : 'another',
        'gethostbynamel' => fn () => gethostbynamel($host) === false ? 'false' : 'a list',
    ];
    $out = '';
    foreach ($cases as $name => $case) {
        try {
            $got = $case();
        } catch (Throwable $e) {
            $got = 'threw ' . $e::class . ': ' . $e->getMessage();
        }
        $out .= "$name: $got\n";
    }
    return $out;
}
`

const hookBytesApp = `<?php
require __DIR__ . '/cases.php';

$app = new Cairo\App();
$app->concurrency(getenv('CAIRO_TEST_MODE'));
$app->http(getenv('CAIRO_HTTP'))->get('/', fn () => Cairo\Http\Response::text(cairo_test_bytes()));
return $app;
`

const hookBytesWant = `connect: secure:x
starttls: secure:x
another passphrase: refused
a name of the peer: refused
a pin that is no digest: refused
a host: refused
a host over TLS: refused
gethostbyname: the name
gethostbynamel: false
`

// oddBytesApp is an app around those cases: its directory, and the
// environment that names a directory of certificates and a passphrase that
// are no UTF-8. The client's key is encrypted with that passphrase.
func oddBytesApp(t *testing.T, ca *testCA, addr string) (string, []string) {
	t.Helper()
	client, clientCert, _ := ca.leaf(t, "bytes-client", x509.ExtKeyUsageClientAuth)
	const pass = "p\xe4ss"
	app := t.TempDir()
	certs := filepath.Join(app, "c\xe4rts")
	if err := os.Mkdir(certs, 0o755); err != nil {
		t.Skipf("no directory of such a name here: %v", err)
	}
	key, err := x509.MarshalECPrivateKey(client.PrivateKey.(*ecdsa.PrivateKey))
	if err != nil {
		t.Fatal(err)
	}
	//lint:ignore SA1019 PHP's passphrase option is for these legacy encrypted keys
	locked, err := x509.EncryptPEMBlock(rand.Reader, "EC PRIVATE KEY", key, []byte(pass), x509.PEMCipherAES256) //nolint:staticcheck
	if err != nil {
		t.Fatal(err)
	}
	clientPEM, err := os.ReadFile(clientCert)
	if err != nil {
		t.Fatal(err)
	}
	caPEM, err := os.ReadFile(filepath.Join(ca.dir, "ca.pem"))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		filepath.Join(certs, "ca.pem"):     caPEM,
		filepath.Join(certs, "client.pem"): append(clientPEM, pem.EncodeToMemory(locked)...),
		filepath.Join(app, "cases.php"):    []byte(hookBytesCases),
		filepath.Join(app, "server.php"):   []byte(hookBytesApp),
		filepath.Join(app, "script.php"):   []byte("<?php require __DIR__ . '/cases.php'; echo cairo_test_bytes();"),
	}
	for name, content := range files {
		if err := os.WriteFile(name, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return app, []string{"CAIRO_TEST_TLS=" + addr, "CAIRO_TEST_DIR=" + certs, "CAIRO_TEST_PASS=" + pass}
}

// What a hooked connect, a TLS handshake and a name lookup ask Go for is
// the app's bytes, which need not be UTF-8: a path, a passphrase, a name.
// They reach Go as they are, so a file at such a path is read and a key
// with such a passphrase is opened, as PHP's own streams do it, and what Go
// cannot use (a host of that name, a peer of that name) fails the call as
// PHP fails it, with false and no exception. In a request of each mode,
// where the fiber waits for Go and in classic mode the thread does, and in
// a script.
func TestHooksSendBytesAsTheyAre(t *testing.T) {
	ca := newTestCA(t)
	cert, _, _ := ca.leaf(t, "bytes", x509.ExtKeyUsageServerAuth, net.ParseIP("127.0.0.1"))
	addr, states := echoTLSServer(t, cert)
	app, env := oddBytesApp(t, ca, addr)

	for _, mode := range []string{"fibers", "isolated", "classic"} {
		at := freeAddr()
		startIn(t, app, at, append(env, "CAIRO_TEST_MODE="+mode), "server.php", "--threads", "1")
		if status, got := body(t, "http://"+at+"/"); status != 200 || string(got) != hookBytesWant {
			t.Errorf("in a request, %s: %d\n%s\nwant\n%s", mode, status, got, hookBytesWant)
		}
	}
	cmd := exec.Command(cairoBin, "php", "-n", filepath.Join(app, "script.php"))
	cmd.Env = append(os.Environ(), env...)
	if out, _ := cmd.CombinedOutput(); string(out) != hookBytesWant {
		t.Errorf("in a script:\n%s\nwant\n%s", out, hookBytesWant)
	}
	for len(states) > 0 {
		<-states
	}
}

const noOptionsApp = `<?php
use Cairo\Http\Response;
use Cairo\Internal\Hooks;

$app = new Cairo\App();
$app->http(getenv('CAIRO_HTTP'))->get('/', function (): Response {
    $addr = getenv('CAIRO_TEST_TLS');
    $connect = is_int(Hooks::connect('tls', $addr, 2.0, [])) ? 'connected' : 'refused';
    $plain = Hooks::connect('tcp', $addr, 2.0);
    $start = !is_int($plain) ? 'no socket' : (is_int(Hooks::startTLS($plain, '127.0.0.1', 2.0, [])) ? 'handshaken' : 'refused');
    return Response::text("$connect, $start\n");
});
return $app;
`

// The options of a TLS request say what to verify, and Go makes no TLS for
// a request that came with none: PHP has one empty array for a list and a
// map, which read as options would verify nothing. The server's certificate
// is one that no check would pass. The hooks are called as C calls them.
func TestTLSWithNoOptionsIsRefused(t *testing.T) {
	cert, _, _ := newTestCA(t).leaf(t, "unknown", x509.ExtKeyUsageServerAuth, net.ParseIP("127.0.0.1"))
	addr, states := echoTLSServer(t, cert)
	app := t.TempDir()
	if err := os.WriteFile(filepath.Join(app, "server.php"), []byte(noOptionsApp), 0o600); err != nil {
		t.Fatal(err)
	}
	at := freeAddr()
	startIn(t, app, at, []string{"CAIRO_TEST_TLS=" + addr}, "server.php", "--threads", "1")
	if status, got := body(t, "http://"+at+"/"); status != 200 || string(got) != "refused, refused\n" {
		t.Errorf("%d %q, want both refused", status, got)
	}
	if len(states) > 0 {
		t.Error("a handshake was made")
	}
}
