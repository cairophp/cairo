package test

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// smallBodies is a php.ini whose largest body is 1500 bytes.
func smallBodies(t *testing.T) string {
	t.Helper()
	ini := filepath.Join(t.TempDir(), "php.ini")
	if err := os.WriteFile(ini, []byte("post_max_size=1500\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return ini
}

// A Rust route's body counts once against maxBodies() while its call waits
// for a place and twice once it has one. With one place and room for three
// bodies, the body of a second request is held beside the first call's two
// and its call runs after: counted twice from the start, it had no room
// and was answered 503.
func TestRustRouteBodyCountsTwiceOnceItHasAPlace(t *testing.T) {
	needsRust(t)
	addr := freeAddr()
	base := startScripts(t, addr, []string{nativeRouteServer(t, addr, `
$http->use(Cairo\Middleware::timeout(0.6));
$http->maxBodies(3000);
$http->post('/waits', new RustRoute('rprobe.waits'));`), "--php-ini", smallBodies(t)}, []string{"CAIRO_NATIVE_WAITS=1"})
	status := make(chan int, 2)
	send := func() {
		resp, err := http.Post(base+"/waits", "text/plain", strings.NewReader(strings.Repeat("x", 1000)))
		if err != nil {
			status <- 0
			return
		}
		resp.Body.Close()
		status <- resp.StatusCode
	}
	go send()
	time.Sleep(300 * time.Millisecond) // the first call has the place, until its context ends
	go send()
	for range 2 {
		if s := <-status; s != http.StatusOK {
			t.Errorf("a body that waits for a place was answered %d: it is held once, and 3000 bytes have room for it", s)
		}
	}
}

// The function gets a copy of its body, so a server whose maxBodies() is
// under twice post_max_size would refuse the largest body whenever it came:
// it does not start.
func TestRustRouteNeedsRoomForItsBodyTwice(t *testing.T) {
	needsRust(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	file := nativeRouteServer(t, freeAddr(), `
$http->maxBodies(2000);
$http->post('/waits', new RustRoute('rprobe.waits'));`)
	out, err := exec.CommandContext(ctx, cairoBin, "serve", file, "--php-ini", smallBodies(t)).CombinedOutput()
	want := "maxBodies() is 2000 bytes and post_max_size 1500"
	if err == nil || !strings.Contains(string(out), want) {
		t.Errorf("err %v, want %q in:\n%s", err, want, out)
	}
}
