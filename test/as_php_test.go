package test

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// formPart is a part of a multipart form: its Content-Disposition behind
// "form-data; ", its Content-Type ("" for none) and what is in it.
type formPart struct{ disposition, contentType, body string }

func multipartOf(parts ...formPart) (body, contentType string) {
	var b strings.Builder
	for _, p := range parts {
		fmt.Fprintf(&b, "--as-php\r\nContent-Disposition: form-data; %s\r\n", p.disposition)
		if p.contentType != "" {
			fmt.Fprintf(&b, "Content-Type: %s\r\n", p.contentType)
		}
		b.WriteString("\r\n" + p.body + "\r\n")
	}
	return b.String() + "--as-php--\r\n", "multipart/form-data; boundary=as-php"
}

// asPHPServers serves testdata/as_php in the three ways: PHP reads the
// request of a folder's script, and Cairo that of the other two.
func asPHPServers(t *testing.T, ini string) (php string, cairo map[string]string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "php.ini")
	if err := os.WriteFile(file, []byte(ini), 0o644); err != nil {
		t.Fatal(err)
	}
	cairo = map[string]string{}
	for _, mode := range []string{"isolated", "classic"} {
		s := serveOnOneThread(t, "testdata/as_php/server.php", "AS_PHP_MODE="+mode, "CAIRO_PHP_INI="+file)
		cairo[mode] = "http://" + s.addr + "/request.php"
	}
	addr := freeAddr()
	serveIn(t, "", addr, []string{"testdata/as_php/site", "--listen", addr}, "CAIRO_PHP_INI="+file)
	return "http://" + addr + "/request.php", cairo
}

func askAsPHP(t *testing.T, url, contentType, body string, headers map[string]string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: status %d, %v\n%s", url, resp.StatusCode, err, b)
	}
	return string(b)
}

// A request that Cairo reads for PHP looks as it does where PHP reads it
// itself: $_GET, $_POST, $_FILES and what $_SERVER says of it.
func TestRequestLooksAsPHPReadsIt(t *testing.T) {
	php, cairo := asPHPServers(t, "upload_max_filesize=1K\nmax_file_uploads=250\n")
	file := func(field, name, body string) formPart {
		return formPart{`name="` + field + `"; filename="` + name + `"`, "text/plain", body}
	}
	value := func(field, body string) formPart { return formPart{`name="` + field + `"`, "", body} }
	var many, empty []formPart
	for i := range 200 {
		many = append(many, file(fmt.Sprintf("f%d", i), "f.txt", "x"))
		empty = append(empty, file("photos[]", "", ""))
	}
	nine := file("nine", "9.txt", "123456789")
	forms := map[string][]formPart{
		"200 files":                 many,
		"200 fields with no file":   empty,
		"files in arrays":           {file("a[b][]", "1.txt", "1"), file("a[b][]", "2.txt", "2"), file("docs[x]", "3.txt", "3"), value("docs2[]", "v")},
		"a file that is too large":  {file("big", "b.txt", strings.Repeat("x", 2000)), nine},
		"MAX_FILE_SIZE":             {value("MAX_FILE_SIZE", "5"), file("four", "4.txt", "1234"), nine},
		"max_file_size after":       {nine, value("max_file_size", "5")},
		"MAX_FILE_SIZE, no number":  {value("MAX_FILE_SIZE", "all"), nine},
		"MAX_FILE_SIZE, below none": {value("MAX_FILE_SIZE", " -1"), nine},
		"MAX_FILE_SIZE of 5 and x":  {value("MAX_FILE_SIZE", "5x"), nine},
		"types": {
			{`name="params"; filename="p.txt"`, "text/plain; charset=utf-8", "p"},
			{`name="none"; filename="n.txt"`, "", "n"},
			{`name="empty"; filename=""`, "application/octet-stream", ""},
		},
	}
	for name, parts := range forms {
		body, contentType := multipartOf(parts...)
		want := askAsPHP(t, php, contentType, body, nil)
		for mode, url := range cairo {
			if got := askAsPHP(t, url, contentType, body, nil); got != want {
				t.Errorf("%s, %s:\n%s\nwhere PHP reads the request:\n%s", mode, name, got, want)
			}
		}
	}
	for _, authorization := range []string{"", "Basic dXNlcjpwYTpzcw==", "basic dXNlcjpw", "Basic dXNlcg==", "Digest username=\"u\"", "Bearer t"} {
		headers := map[string]string{"Authorization": authorization}
		want := askAsPHP(t, php+"?a=1&b[]=2", "application/x-www-form-urlencoded", "c=3&d[e]=4", headers)
		for mode, url := range cairo {
			if got := askAsPHP(t, url+"?a=1&b[]=2", "application/x-www-form-urlencoded", "c=3&d[e]=4", headers); got != want {
				t.Errorf("%s, Authorization %q:\n%s\nwhere PHP reads the request:\n%s", mode, authorization, got, want)
			}
		}
	}
}

// The files past max_file_uploads are left out, and a field that no file
// was chosen for is none of them.
func TestEmptyFileFieldsCountForNoUpload(t *testing.T) {
	php, cairo := asPHPServers(t, "max_file_uploads=2\n")
	parts := []formPart{}
	for i := range 6 {
		parts = append(parts, formPart{fmt.Sprintf(`name="e%d"; filename=""`, i), "application/octet-stream", ""},
			formPart{fmt.Sprintf(`name="f%d"; filename="f.txt"`, i), "text/plain", "x"})
	}
	body, contentType := multipartOf(parts...)
	want := askAsPHP(t, php, contentType, body, nil)
	if !strings.Contains(want, `"f1"`) || strings.Contains(want, `"f2"`) {
		t.Fatalf("where PHP reads the request: %s", want)
	}
	for mode, url := range cairo {
		if got := askAsPHP(t, url, contentType, body, nil); got != want {
			t.Errorf("%s:\n%s\nwhere PHP reads the request:\n%s", mode, got, want)
		}
	}
}
