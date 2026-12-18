package admin

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSocketIsTheAppDirectorysOwn(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	base := t.TempDir()
	a, b := filepath.Join(base, "a"), filepath.Join(base, "b")
	for _, d := range []string{a, b} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(a, link); err != nil {
		t.Fatal(err)
	}
	if Socket(a) == Socket(b) {
		t.Error("two apps share a socket")
	}
	if Socket(a) != Socket(link) || Socket(a) != Socket(a+"/") {
		t.Error("one app reached another way has another socket")
	}
	if filepath.Dir(Socket(a)) != SocketDir() {
		t.Errorf("%s is not in %s", Socket(a), SocketDir())
	}
}

// A client connects only to a socket of the user's in a directory that the
// user alone may use: one in an open directory, or through a link, could be
// another user's.
func TestDialRefusesASocketThatCouldBeAnotherUsers(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		mode os.FileMode
		link bool
	}{{"open", 0o777, false}, {"group", 0o750, false}, {"linked", 0o700, true}} {
		base := t.TempDir()
		dir := filepath.Join(base, "run")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, c.mode); err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("unix", filepath.Join(dir, "a.sock"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"version":"fake"}`) }))
		path := filepath.Join(dir, "a.sock")
		if c.link {
			if err := os.Symlink(dir, filepath.Join(base, "link")); err != nil {
				t.Fatal(err)
			}
			path = filepath.Join(base, "link", "a.sock")
		}
		if info, err := Dial(path).Info(ctx); err == nil {
			t.Errorf("%s directory: the client took %+v from its socket, want it refused", c.name, info)
		}
	}
}

// A file that is no socket is no admin socket.
func TestDialRefusesAFileThatIsNoSocket(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "a.sock")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Dial(path).Info(context.Background()); err == nil || !strings.Contains(err.Error(), "not a socket") {
		t.Errorf("got %v, want the file refused as no socket", err)
	}
}
