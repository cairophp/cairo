package test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"testing"
)

// postFiles sends one file part per field name and returns the answer's body.
func postFiles(t *testing.T, url string, fields ...string) string {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, field := range fields {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", `form-data; name="`+field+`"; filename="a.txt"`)
		w, _ := mw.CreatePart(h)
		_, _ = w.Write([]byte("text"))
	}
	_ = mw.Close()
	resp, err := http.Post(url, mw.FormDataContentType(), &body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		t.Fatalf("status %d: %s", resp.StatusCode, b)
	}
	return string(b)
}

// The name of a file's field is the client's. Whatever it holds, $_FILES
// has only what Go wrote for a file: a name cannot add an entry of its own
// with a tmp_name it chose, and a name PHP would not take is no upload.
func TestFileFieldNameCannotForgeAnUpload(t *testing.T) {
	s := serveOnOneThread(t, "../examples/isolated/server.php")
	forged := "x[a]&avatar[name]=a.png&avatar[type]=image/png&avatar[tmp_name]=/etc/passwd" +
		"&avatar[error]=0&avatar[size]=1&avatar[full_path]=a.png&z["
	body := postFiles(t, "http://"+s.addr+"/files", forged, "x&y[tmp_name]=/etc/passwd", "docs[a][b]", "open[", "junk[a]b")
	var files map[string]map[string]any
	decode(t, body, &files)
	for name, entry := range files {
		tmp, _ := json.Marshal(entry["tmp_name"])
		if strings.Contains(string(tmp), "/etc/passwd") {
			t.Errorf("$_FILES[%q] has a tmp_name of the client's: %s", name, tmp)
		}
	}
	if _, ok := files["avatar"]; ok {
		t.Errorf("the field's name added $_FILES['avatar']: %s", body)
	}
	for _, refused := range []string{"x", "open", "junk"} {
		if _, ok := files[refused]; ok {
			t.Errorf("$_FILES[%q] is there, and PHP takes no file under such a name: %s", refused, body)
		}
	}
	docs, _ := files["docs"]["name"].(map[string]any)
	if inner, _ := docs["a"].(map[string]any); inner["b"] != "a.txt" {
		t.Errorf("$_FILES['docs']['name']['a']['b'] is not the file's name: %s", body)
	}
}

// A PSR-7 request has its files nested as PHP nests a form, and no deeper:
// a field named with thousands of brackets built a tree as deep, and
// freeing it ran the fiber out of its stack.
func TestPSR7FilesNestAsDeepAsPHPAllows(t *testing.T) {
	base := startFrameworks(t, "fibers")
	deep := "f" + strings.Repeat("[a]", 20000)
	var out struct {
		Files map[string]any
	}
	decode(t, postFiles(t, base+"/psr/echo", deep, "docs[x][]", "doc"), &out)
	if _, ok := out.Files["f"]; ok {
		t.Errorf("a field nested 20000 deep is in the request's files")
	}
	docs, _ := out.Files["docs"].(map[string]any)
	if list, _ := docs["x"].([]any); len(list) != 1 {
		t.Errorf("docs[x][] is not a list of one file: %v", out.Files["docs"])
	}
	if out.Files["doc"] == nil {
		t.Errorf("the file under doc is missing: %v", out.Files)
	}
	// The thread is still there for the next request.
	decode(t, postFiles(t, base+"/psr/echo", "doc"), &out)
}
