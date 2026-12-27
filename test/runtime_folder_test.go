package test

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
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

// A server that is killed removes nothing. Its folder says that its process
// is gone (the lock that the process held is free), and the next server
// that starts with the same temporary directory removes it, and leaves the
// folder of a server that runs.
func TestAStartRemovesTheFolderOfAKilledServer(t *testing.T) {
	tmp := t.TempDir()
	start := func() (*exec.Cmd, *syncBuffer) {
		addr, logs := freeAddr(), &syncBuffer{}
		cmd := exec.Command(cairoBin, "serve", "testdata/local-late/server.php", "--threads", "1")
		cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr, "TMPDIR="+tmp)
		cmd.Stdout, cmd.Stderr = logs, logs
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
		if err := waitFor(addr, 20*time.Second); err != nil {
			t.Fatalf("%v\n%s", err, logs.String())
		}
		return cmd, logs
	}
	folders := func() []string {
		found, err := filepath.Glob(filepath.Join(tmp, "cairo-runtime-*"))
		if err != nil {
			t.Fatal(err)
		}
		return found
	}

	killed, _ := start()
	left := folders()
	if len(left) != 1 {
		t.Fatalf("a running server has the folders %v", left)
	}
	_ = killed.Process.Kill()
	_ = killed.Wait()
	if _, err := os.Stat(left[0]); err != nil {
		t.Fatalf("the killed server's folder: %v", err)
	}

	running, _ := start()
	next, logs := start()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(left[0]); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the killed server's folder is still there:\n%s", logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if now := folders(); len(now) != 2 {
		t.Errorf("two servers run, with the folders %v", now)
	}
	for _, cmd := range []*exec.Cmd{running, next} {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	}
	if now := folders(); len(now) != 0 {
		t.Errorf("the servers stopped and left %v", now)
	}
}
