package admin

import (
	"os"
	"path/filepath"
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
