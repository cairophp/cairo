package test

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// upload posts one file of size bytes as field doc and returns the answer.
func upload(t *testing.T, url string, size int) (int, string) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	w, _ := mw.CreateFormFile("doc", "doc.bin")
	_, _ = w.Write(bytes.Repeat([]byte("x"), size))
	_ = mw.Close()
	resp, err := http.Post(url, mw.FormDataContentType(), &body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.TrimSpace(string(b))
}

// php.ini's limits on uploads and bodies hold outside classic mode too,
// where Go reads the form: they did nothing there.
func TestPHPIniLimitsUploads(t *testing.T) {
	ini := filepath.Join(t.TempDir(), "php.ini")
	if err := os.WriteFile(ini, []byte("upload_max_filesize=1K\npost_max_size=1M\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := serveOnOneThread(t, "../examples/uploads/server.php", "CAIRO_PHP_INI="+ini)
	url := "http://" + s.addr + "/files"
	if _, got := upload(t, url, 512); got != `[{"field":"doc","error":0,"size":512}]` {
		t.Errorf("a file under upload_max_filesize: %s", got)
	}
	if _, got := upload(t, url, 200<<10); got != `[{"field":"doc","error":1,"size":0}]` {
		t.Errorf("a file of 200 KB with upload_max_filesize=1K: %s, want UPLOAD_ERR_INI_SIZE", got)
	}
	if status, _ := upload(t, url, 2<<20); status != http.StatusRequestEntityTooLarge {
		t.Errorf("a body of 2 MiB with post_max_size=1M: status %d, want 413", status)
	}

	if err := os.WriteFile(ini, []byte("file_uploads=Off\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s = serveOnOneThread(t, "../examples/uploads/server.php", "CAIRO_PHP_INI="+ini)
	if _, got := upload(t, "http://"+s.addr+"/files", 512); got != `[]` {
		t.Errorf("file_uploads=Off: %s, want no file", got)
	}
}

// $http->maxBodies() bounds what the server holds of all requests at once.
func TestMaxBodies(t *testing.T) {
	s := serveOnOneThread(t, "../examples/uploads/server.php", "CAIRO_MAX_BODIES=102400")
	url := "http://" + s.addr + "/files"
	if status, got := upload(t, url, 50<<10); status != 200 {
		t.Fatalf("a body within the budget: %d %s", status, got)
	}
	if status, _ := upload(t, url, 200<<10); status != http.StatusServiceUnavailable {
		t.Fatalf("a body past the budget: status %d, want 503", status)
	}
	if status, got := upload(t, url, 50<<10); status != 200 {
		t.Fatalf("after the refused one: %d %s", status, got)
	}
}

// In fiber mode a thread serves many requests at once, and an upload is
// its request's alone: another request cannot pass it for its own.
func TestUploadBelongsToItsRequest(t *testing.T) {
	s := serveOnOneThread(t, "../examples/uploads/server.php")
	held := make(chan string, 1)
	go func() {
		_, body := upload(t, "http://"+s.addr+"/hold?seconds=1", 16)
		held <- body
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err := s.fetch("/foreign")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got, `"path":true`) {
			if got != `{"path":true,"is_upload":false,"moved":false}` {
				t.Errorf("another request's upload: %s", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the holding request never came")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := <-held; got != `{"mine":true}` {
		t.Errorf("the request's own upload: %s", got)
	}
}
