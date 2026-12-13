package test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"
	"time"
)

// 'auto' is a thread for each CPU the process may use, which in a container
// with a CPU limit is the limit and not the machine's CPUs: limited to 2
// CPUs, a server that names no number starts 2 request threads. Each thread
// boots the app, so a thread for each CPU of a large host was many times
// the memory, on CPUs the container never gets.
//
// The container has the binary and nothing else, so the test needs the
// static one, docker, and a machine with more CPUs than the limit.
func TestAutoThreadsCountAContainersCPULimit(t *testing.T) {
	if os.Getenv("CAIRO_TEST_STATIC") == "" {
		t.Skip("set CAIRO_TEST_STATIC=1 and CAIRO_TEST_BIN to a static build, which runs in a container of its own")
	}
	if runtime.NumCPU() < 3 {
		t.Skipf("a limit of 2 CPUs limits nothing on a machine with %d", runtime.NumCPU())
	}
	if exec.Command("docker", "info").Run() != nil {
		t.Skip("no docker to limit the CPUs with")
	}
	bin, err := filepath.Abs(cairoBin)
	if err != nil {
		t.Fatal(err)
	}
	app, err := filepath.Abs("testdata/auto-threads")
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("cairo-test-cpus-%d", os.Getpid())
	pack := exec.Command("sh", "-c", `tar -cf - -C "$1" "$2" | docker import - "$3"`, "sh", filepath.Dir(bin), filepath.Base(bin), name)
	if out, err := pack.CombinedOutput(); err != nil {
		t.Fatalf("an image of the binary: %v\n%s", err, out)
	}
	logs := &syncBuffer{}
	serve := exec.Command("docker", "run", "--rm", "--name", name, "--cpus", "2", "--tmpfs", "/tmp",
		"-v", app+":/app:ro", name, "/"+filepath.Base(bin), "serve", "/app/server.php")
	serve.Stderr = logs
	if err := serve.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", name).Run()
		_ = serve.Wait()
		_ = exec.Command("docker", "rmi", name).Run()
	})

	threads := regexp.MustCompile(`php threads started.* request_threads=(\d+)`)
	for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if m := threads.FindStringSubmatch(logs.String()); m != nil {
			if m[1] != "2" {
				t.Errorf("request threads of a server limited to 2 CPUs on a machine with %d: %s", runtime.NumCPU(), m[1])
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the server in the container did not start within 60s\n%s", logs.String())
		}
	}
}
