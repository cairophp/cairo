package test

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The server writes its PHP files into a folder of the temporary directory
// when it starts and removes it when it stops. A start that fails removes
// it too: a server file that throws, and an address that another program
// listens on, which is found after PHP has started.
func TestAFailedStartLeavesNoRuntimeFolder(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	for name, tc := range map[string]struct{ file, addr string }{
		"the server file throws":   {"testdata/start-fails/server.php", freeAddr()},
		"the address is in use":    {"testdata/local-late/server.php", taken.Addr().String()},
		"a file that is not there": {"testdata/start-fails/none.php", freeAddr()},
	} {
		t.Run(name, func(t *testing.T) {
			tmp := t.TempDir()
			cmd := exec.Command(cairoBin, "serve", tc.file, "--threads", "1")
			cmd.Env = append(os.Environ(), "CAIRO_HTTP="+tc.addr, "TMPDIR="+tmp)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("the server started and stopped without an error:\n%s", out)
			}
			left, err := filepath.Glob(filepath.Join(tmp, "cairo-runtime-*"))
			if err != nil {
				t.Fatal(err)
			}
			if len(left) > 0 {
				t.Errorf("the failed start left %v:\n%s", left, out)
			}
		})
	}
}
