package test

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A script whose client leaves while it runs: Go tells the thread, which has
// ended that request by the time it reads of it. The thread's next request
// is served as every other one, by PHP's own request: its form and its
// upload are read.
func TestTheRequestAfterAClientThatLeft(t *testing.T) {
	const upload = `<?php echo $_POST["name"] ?? "no field", " ", file_get_contents($_FILES["f"]["tmp_name"] ?? "data:,no file"), " ", strlen(file_get_contents("php://input")), " ", class_exists("Cairo\\App", false) ? "runtime" : "php";`
	folder, declared := t.TempDir(), t.TempDir()
	for name, code := range map[string]string{
		filepath.Join(folder, "slow.php"):               `<?php usleep(400000);`,
		filepath.Join(folder, "upload.php"):             upload,
		filepath.Join(declared, "public", "slow.php"):   `<?php usleep(400000);`,
		filepath.Join(declared, "public", "upload.php"): upload,
		filepath.Join(declared, "server.php"): `<?php
$app = (new Cairo\App())->concurrency('classic')->threads(1);
$app->http(getenv('ADDR'))->scripts(__DIR__ . '/public');
return $app;`,
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(code), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, serve := range map[string]func(addr string) []string{
		"a folder":       func(addr string) []string { return []string{folder, "--listen", addr, "--threads", "1"} },
		"a declared app": func(string) []string { return []string{filepath.Join(declared, "server.php")} },
	} {
		t.Run(name, func(t *testing.T) {
			addr := freeAddr()
			base := startScripts(t, addr, serve(addr), []string{"ADDR=" + addr})
			for range 3 {
				ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/slow.php", nil)
				if resp, err := http.DefaultClient.Do(req); err == nil {
					resp.Body.Close()
					t.Fatal("the script was answered before its client left")
				}
				cancel()
				time.Sleep(500 * time.Millisecond) // the script is over, and the thread waits for its next request
				if got := postUpload(t, base+"/upload.php"); got != "Mona a file 0 php" {
					t.Fatalf("the next request got %q", got)
				}
			}
		})
	}
}

// postUpload sends a form with a field and a file, and returns the answer.
func postUpload(t *testing.T, url string) string {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	_ = form.WriteField("name", "Mona")
	file, err := form.CreateFormFile("f", "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(file, "a file")
	form.Close()
	resp, err := http.Post(url, form.FormDataContentType(), &body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

// A script that waits through Cairo while the code is reloaded: its thread is
// replaced, and ends once the script is answered. A thread that stays has the
// app's memory for as long as the server runs.
func TestAThreadEndsAfterAScriptThatWaitedThroughAReload(t *testing.T) {
	dir, addr := t.TempDir(), freeAddr()
	if err := os.WriteFile(filepath.Join(dir, "wait.php"), []byte(`<?php Cairo\sleep(0.3); echo "waited";`), 0o644); err != nil {
		t.Fatal(err)
	}
	var logs syncBuffer
	cmd := exec.Command(cairoBin, "serve", dir, "--listen", addr, "--threads", "1")
	cmd.Stdout, cmd.Stderr = os.Stderr, io.MultiWriter(os.Stderr, &logs)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	if err := waitFor(addr, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	reload := func(n int) {
		answer := make(chan string, 1)
		go func() {
			resp, err := http.Get("http://" + addr + "/wait.php")
			if err != nil {
				answer <- err.Error()
				return
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			answer <- string(body)
		}()
		time.Sleep(100 * time.Millisecond) // the script waits by now
		_ = cmd.Process.Signal(syscall.SIGUSR1)
		if got := <-answer; got != "waited" {
			t.Fatalf("the script was answered %q", got)
		}
		waitUntil(t, "the code is reloaded", func() bool { return strings.Count(logs.String(), "php code reloaded") == n })
	}
	threads := func() int {
		tasks, err := os.ReadDir("/proc/" + strconv.Itoa(cmd.Process.Pid) + "/task")
		if err != nil {
			t.Fatal(err)
		}
		return len(tasks)
	}
	reload(1)
	const reloads = 8
	before := threads()
	for n := range reloads {
		reload(n + 2)
	}
	// Go starts a thread of its own now and then, and never one a reload.
	waitUntil(t, "the replaced threads end", func() bool { return threads() <= before+reloads/2 })
}
