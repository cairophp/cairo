package test

import (
	"crypto/x509"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// asyncTLSScript connects to $ADDR over TLS with a connect that it asked
// for with STREAM_CLIENT_ASYNC_CONNECT, sends ECHO and prints the answer or
// the error.
const asyncTLSScript = `
$ctx = stream_context_create(['ssl' => ['cafile' => getenv('CAFILE')]]);
$flags = STREAM_CLIENT_CONNECT | STREAM_CLIENT_ASYNC_CONNECT;
$s = @stream_socket_client('tls://' . getenv('ADDR'), $no, $err, 5, $flags, $ctx);
if ($s === false) {
    echo 'error: ', $err;
    exit;
}
fwrite($s, "ECHO hello\n");
echo trim((string) fgets($s));
`

// A TLS stream is one whose server was checked and whose bytes are
// encrypted whichever connect it was opened with. With
// STREAM_CLIENT_ASYNC_CONNECT too, where PHP's ext/openssl handshakes before
// stream_socket_client() returns: in a request, on a persistent stream, on
// an offload thread and in a script.
func TestTLSStreamOpenedWithAsyncConnect(t *testing.T) {
	ca, other := newTestCA(t), newTestCA(t)
	cert, _, _ := ca.leaf(t, "async", x509.ExtKeyUsageServerAuth, net.ParseIP("127.0.0.1"))
	addr, states := echoTLSServer(t, cert)
	caFile, otherFile := filepath.Join(ca.dir, "ca.pem"), filepath.Join(other.dir, "ca.pem")

	modes := [][]string{
		{"async"}, {"async", "scheme=ssl"}, {"async", "scheme=tlsv1.3"},
		{"async", "persistent"}, {"async", "offload"},
	}
	for _, mode := range modes {
		name := strings.Join(mode, " ")
		// The echo is the server's answer over TLS: it answers nobody whose
		// handshake it did not see.
		if got := tlsWith(t, addr, map[string]any{"cafile": caFile}, mode...); got.Echo != "secure:hello" {
			t.Errorf("%s: %+v, want the server's answer over TLS", name, got)
		}
		if got := tlsWith(t, addr, map[string]any{"cafile": otherFile}, mode...); got.Echo != "" || got.Error == "" {
			t.Errorf("%s, a server of another authority: %+v, want an error", name, got)
		}
	}

	// A plain socket's connect with that flag stays PHP's own, which waits
	// for nothing, and TLS is started on it afterwards as on any other.
	plain, _ := startTLSServer(t, cert, 0)
	if got := tlsWith(t, plain, map[string]any{"cafile": caFile}, "async", "starttls"); got.Echo != "secure:hello" {
		t.Errorf("async starttls: %+v, want the server's answer over TLS", got)
	}

	scripts := []struct {
		name   string
		env    string // one variable more, or none
		cafile string
		want   string // what the output begins with
	}{
		{"a script", "", caFile, "secure:hello"},
		{"a script, a server of another authority", "", otherFile, "error:"},
		{"a script outside any fiber", "CAIRO_SCHEDULER=off", caFile, "secure:hello"},
		{"a script outside any fiber, a server of another authority", "CAIRO_SCHEDULER=off", otherFile, "error:"},
	}
	for _, s := range scripts {
		cmd := exec.Command(cairoBin, "php", "-n", "-r", asyncTLSScript)
		cmd.Env = append(os.Environ(), "ADDR="+addr, "CAFILE="+s.cafile)
		if s.env != "" {
			cmd.Env = append(cmd.Env, s.env)
		}
		out, _ := cmd.CombinedOutput()
		if got := strings.TrimSpace(string(out)); !strings.HasPrefix(got, s.want) {
			t.Errorf("%s: %q, want it to begin with %q", s.name, got, s.want)
		}
	}
	for len(states) > 0 {
		<-states
	}
}
