package test

import (
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"sync"
	"testing"
)

// The umask is the process's, so every PHP thread has the same one. Reading
// it sets nothing: umask() with no argument on several threads at once, and
// the mode that move_uploaded_file() gives a file, leave the process with
// the umask it had. umask() with an argument sets it and says what it was,
// and PHP puts that one back when the script's request ends.
func TestReadingTheUmaskSetsNothing(t *testing.T) {
	addr := freeAddr()
	base := startScripts(t, addr, []string{"testdata/umask/site", "--listen", addr, "--threads", "4", "--offload-threads", "1"}, nil)
	get := func(path string) string {
		t.Helper()
		resp, body := classicGet(t, http.DefaultClient, base+path)
		if resp.StatusCode != 200 {
			t.Fatalf("GET %s: status %d: %s", path, resp.StatusCode, body)
		}
		return body
	}
	at := get("/umask.php")
	mask, err := strconv.ParseUint(at, 8, 32)
	if err != nil {
		t.Skipf("the kernel does not tell the umask of a process: %q", at)
	}
	together := func(n int, each func() error) {
		t.Helper()
		var wg sync.WaitGroup
		errs := make(chan error, n)
		for range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs <- each()
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
	}

	together(8, func() error {
		resp, err := http.Get(base + "/umask.php?n=20000")
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if seen, _ := io.ReadAll(resp.Body); string(seen) != at {
			return fmt.Errorf("20000 calls of umask() read %s, want %s every time", seen, at)
		}
		return nil
	})
	if now := get("/umask.php"); now != at {
		t.Fatalf("after umask() was read on four threads at once the process has the umask %s, it had %s", now, at)
	}

	mode := strconv.FormatUint(0o666&^mask, 8)
	together(4, func() error {
		for range 50 {
			var form bytes.Buffer
			w := multipart.NewWriter(&form)
			part, _ := w.CreateFormFile("doc", "notes.txt")
			_, _ = part.Write([]byte("uploaded text"))
			_ = w.Close()
			resp, err := http.Post(base+"/upload.php", w.FormDataContentType(), &form)
			if err != nil {
				return err
			}
			got, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if string(got) != mode {
				return fmt.Errorf("a moved upload has the mode %s, want %s", got, mode)
			}
		}
		return nil
	})
	if now := get("/umask.php"); now != at {
		t.Fatalf("after uploads were moved on four threads at once the process has the umask %s, it had %s", now, at)
	}

	if set := get("/umask.php?set=27"); set != at+",27" {
		t.Errorf("umask(027) and then umask() said %s, want %s,27", set, at)
	}
	if now := get("/umask.php"); now != at {
		t.Errorf("after the request that set the umask the process has the umask %s, it had %s", now, at)
	}
}
