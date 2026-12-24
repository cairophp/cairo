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

// tlsOptionsHeldScript connects over TLS with an option that is an object
// where a number is read: it warns and counts as 1. The script's error
// handler writes the stream's context on that warning. "off" and "on" turn
// the check of the peer's chain off and on, and "more" adds options until
// PHP has moved the list, then takes memory of the size the list had (a
// few times: PHP hands out the block that was freed last).
const tlsOptionsHeldScript = `<?php
final class NoNumber {}
$how = $argv[1];
$ssl = ['security_level' => new NoNumber(), 'verify_peer' => $how !== 'on'];
if (getenv('CAIRO_TEST_CA') !== false) {
    $ssl['cafile'] = getenv('CAIRO_TEST_CA');
}
$ctx = stream_context_create(['ssl' => $ssl]);
$kept = [];
set_error_handler(function () use ($ctx, $how, &$kept) {
    if ($kept !== []) {
        return true; // once: a connect that fails warns too
    }
    $kept[] = $how;
    if ($how !== 'more') {
        stream_context_set_option($ctx, 'ssl', 'verify_peer', $how === 'on');
        return true;
    }
    for ($i = 0; $i < 64; $i++) {
        stream_context_set_option($ctx, 'ssl', "later$i", 1);
    }
    for ($i = 0; $i < 8; $i++) {
        $kept[] = str_repeat("\xff", 290);
    }
    return true;
});
$s = stream_socket_client('tls://' . getenv('CAIRO_TEST_TLS'), $no, $err, 5, STREAM_CLIENT_CONNECT, $ctx);
if ($s === false) {
    exit('refused');
}
fwrite($s, "ECHO x\n");
echo trim((string) fgets($s));
`

// The "ssl" options of a connect are those its context had when the connect
// began. Reading them can run code of the app (a value that is no number
// warns where a number is read, and the app handles the warning), and what
// that code writes into the context is for the next connect: this one reads
// on over the options it began with, which stay where they are.
func TestTLSOptionsAreThoseTheConnectBeganWith(t *testing.T) {
	ca := newTestCA(t)
	cert, _, _ := ca.leaf(t, "held", x509.ExtKeyUsageServerAuth, net.ParseIP("127.0.0.1"))
	addr, _ := echoTLSServer(t, cert)
	script := filepath.Join(t.TempDir(), "held.php")
	if err := os.WriteFile(script, []byte(tlsOptionsHeldScript), 0o600); err != nil {
		t.Fatal(err)
	}
	authority := "CAIRO_TEST_CA=" + filepath.Join(ca.dir, "ca.pem")
	for _, c := range []struct{ name, how, authority, want string }{
		// No authority is named, so nothing vouches for the server's certificate.
		{"the check of the chain is turned off meanwhile", "off", "", "refused"},
		{"the check of the chain is turned on meanwhile", "on", "", "secure:x"},
		{"options are added meanwhile", "more", authority, "secure:x"},
	} {
		cmd := exec.Command(cairoBin, "php", "-n", script, c.how)
		cmd.Env = append(os.Environ(), "CAIRO_TEST_TLS="+addr)
		if c.authority != "" {
			cmd.Env = append(cmd.Env, c.authority)
		}
		out, err := cmd.CombinedOutput()
		if got := strings.TrimSpace(string(out)); err != nil || got != c.want {
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}
