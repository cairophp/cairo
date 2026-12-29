package test

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// A client that leaves takes nothing from PHP code that runs on: the files of
// its form are there until PHP is done with the request, as under PHP-FPM,
// and gone right after.
func TestAnUploadStaysForTheCodeThatRunsOn(t *testing.T) {
	const app = `<?php
use Cairo\Http\{Request, Response};
$app = new Cairo\App();
$app->threads(1);
if (getenv('MODE') !== 'fiber') {
    $app->concurrency(getenv('MODE'));
}
$http = $app->http(getenv('ADDR'));
$read = function (Request $req): void {
    $file = $req->file('f');
    $got = $file->contents();
    $file->moveTo(__DIR__ . '/moved');
    file_put_contents(__DIR__ . '/result.next', $got . ', moved ' . file_get_contents(__DIR__ . '/moved'));
    rename(__DIR__ . '/result.next', __DIR__ . '/result');
};
$http->post('/computes', function (Request $req) use ($read): Response {
    for ($end = hrtime(true) + 400_000_000; hrtime(true) < $end;) {
        md5('x');
    }
    $read($req);
    return Response::text('late');
});
$http->post('/waits', function (Request $req, Cairo\Context $ctx) use ($read): Response {
    $ctx->withoutCancel(5)->run(function () use ($req, $read) {
        Cairo\sleep(0.4);
        $read($req);
    });
    return Response::text('late');
});
return $app;`
	for _, mode := range []string{"fiber", "isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			dir, tmp, addr := t.TempDir(), t.TempDir(), freeAddr()
			server := filepath.Join(dir, "server.php")
			if err := os.WriteFile(server, []byte(app), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(cairoBin, "serve", server)
			cmd.Env = append(os.Environ(), "ADDR="+addr, "MODE="+mode, "TMPDIR="+tmp)
			cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			stop := sync.OnceValue(func() error {
				_ = cmd.Process.Signal(os.Interrupt)
				return cmd.Wait()
			})
			t.Cleanup(func() { _ = stop() })
			if err := waitFor(addr, 20*time.Second); err != nil {
				t.Fatal(err)
			}
			result := filepath.Join(dir, "result")
			read := func(path string) {
				t.Helper()
				waitUntil(t, path+" reads its upload", func() bool { _, err := os.Stat(result); return err == nil })
				if got, _ := os.ReadFile(result); string(got) != "a file, moved a file" {
					t.Errorf("%s: PHP read %q of the upload", path, got)
				}
				_ = os.Remove(result)
			}
			for _, path := range []string{"/computes", "/waits"} {
				leaveAfterUpload(t, "http://"+addr+path, 150*time.Millisecond)
				read(path)
			}
			// The second file of the form, which nobody moved.
			waitUntil(t, "the uploads are removed", func() bool { return len(filesWith(t, tmp, "left alone")) == 0 })

			// A server that stops waits for the code that runs on.
			leaveAfterUpload(t, "http://"+addr+"/waits", 150*time.Millisecond)
			if err := stop(); err != nil {
				t.Fatal(err)
			}
			read("/waits as the server stops")
			if left, _ := filepath.Glob(filepath.Join(tmp, "cairo-uploads-*")); len(left) != 0 {
				t.Errorf("the server left %v", left)
			}
		})
	}
}

// The same of a program that serves by itself (cairo run), whose servers are
// no declaration's: what is left of its uploads goes with the process.
func TestAProgramLeavesNoUpload(t *testing.T) {
	const code = `<?php
use Cairo\Http\{Request, Response, Server};
$http = new Server(getenv('CAIRO_HTTP'));
$http->post('/', function (Request $req, Cairo\Context $ctx): Response {
    $ctx->withoutCancel(5)->run(fn () => Cairo\sleep(0.4));
    return Response::text('late');
});
$http->serve();`
	for _, threads := range []string{"1", "2"} {
		t.Run("threads "+threads, func(t *testing.T) {
			dir, tmp := t.TempDir(), t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "main.php"), []byte(code), 0o644); err != nil {
				t.Fatal(err)
			}
			p := serveProgram(t, dir, []string{"--threads", threads, "main.php"}, "TMPDIR="+tmp)
			leaveAfterUpload(t, "http://"+p.addr+"/", 150*time.Millisecond)
			if status := p.stop(); status != 0 {
				t.Errorf("exit status %d", status)
			}
			if left, _ := filepath.Glob(filepath.Join(tmp, "cairo-uploads-*")); len(left) != 0 {
				t.Errorf("the program left %v", left)
			}
		})
	}
}

// leaveAfterUpload sends a form with two files to url, and leaves after d.
func leaveAfterUpload(t *testing.T, url string, d time.Duration) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for field, text := range map[string]string{"f": "a file", "g": "left alone"} {
		file, err := form.CreateFormFile(field, field+".txt")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write([]byte(text))
	}
	form.Close()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
		t.Fatalf("%s answered %d before its client left", url, resp.StatusCode)
	}
}

// filesWith lists the files under dir that hold text.
func filesWith(t *testing.T, dir, text string) (found []string) {
	t.Helper()
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if b, err := os.ReadFile(path); err == nil && strings.Contains(string(b), text) {
				found = append(found, path)
			}
		}
		return nil
	})
	return found
}
