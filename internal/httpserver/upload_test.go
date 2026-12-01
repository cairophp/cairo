package httpserver

import (
	"bytes"
	"mime/multipart"
	"net/textproto"
	"os"
	"path/filepath"
	"testing"
)

// form builds a multipart body of fields ("name": no file name) and files.
func form(t *testing.T, parts [][3]string) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, p := range parts {
		h := textproto.MIMEHeader{}
		disp := `form-data; name="` + p[0] + `"`
		if p[1] != "" {
			disp += `; filename="` + p[1] + `"`
		}
		h.Set("Content-Disposition", disp)
		w, _ := mw.CreatePart(h)
		_, _ = w.Write([]byte(p[2]))
	}
	_ = mw.Close()
	return body.Bytes(), mw.FormDataContentType()
}

func testIntake(t *testing.T, in Inputs) *intake {
	t.Helper()
	in.UploadTmpDir = t.TempDir()
	return newIntake(in, 0, 0)
}

// php.ini's limits on a form are applied where the form is read.
func TestMultipartFollowsPHPsLimits(t *testing.T) {
	parts := [][3]string{{"a", "", "1"}, {"b", "", "2"}, {"c", "", "3"}, {"small", "s.txt", "1234"}, {"big", "b.txt", "123456789"}, {"more", "m.txt", "x"}}
	body, ct := form(t, parts)

	in := defaultInputs
	in.MaxInputVars, in.UploadMaxFilesize, in.MaxFileUploads, in.MaxParts = 2, 8, 2, 10
	it := testIntake(t, in)
	f, err := it.parseMultipart(body, ct)
	if err != nil {
		t.Fatal(err)
	}
	defer f.cleanup()
	if len(f.fields) != 2 {
		t.Errorf("%d fields with max_input_vars=2", len(f.fields))
	}
	if len(f.files) != 2 || f.files[0].Error != uploadOK || f.files[0].Size != 4 {
		t.Fatalf("files %+v, want two with the first one whole", f.files)
	}
	if big := f.files[1]; big.Error != uploadIniSize || big.TmpName != "" || big.Size != 0 {
		t.Errorf("a file past upload_max_filesize: %+v, want UPLOAD_ERR_INI_SIZE and no file", big)
	}
	if left, _ := filepath.Glob(filepath.Join(it.uploads.path, "*")); len(left) != 1 {
		t.Errorf("%d files kept, want the one that fits", len(left))
	}

	in.FileUploads = false
	if f, err = testIntake(t, in).parseMultipart(body, ct); err != nil || len(f.files) != 0 {
		t.Errorf("file_uploads=Off: %d files, %v", len(f.files), err)
	}

	in.MaxParts = 3
	if _, err = testIntake(t, in).parseMultipart(body, ct); err == nil {
		t.Error("a form of 6 parts passed max_multipart_body_parts=3")
	}
}

// Uploaded files are kept in a directory of the server's own, which
// nobody else can list or write to, and which goes when the server stops.
func TestUploadsAreInAPrivateDirectory(t *testing.T) {
	it := testIntake(t, defaultInputs)
	body, ct := form(t, [][3]string{{"doc", "d.txt", "text"}})
	f, err := it.parseMultipart(body, ct)
	if err != nil || len(f.files) != 1 {
		t.Fatal(f, err)
	}
	dir := filepath.Dir(f.files[0].TmpName)
	st, err := os.Stat(dir)
	if err != nil || st.Mode().Perm() != 0o700 || dir == it.UploadTmpDir {
		t.Fatalf("upload directory %s: %v, %v: want one of its own with mode 0700", dir, st.Mode(), err)
	}
	it.uploads.remove()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the upload directory is still there after the server stopped: %v", err)
	}
}

func TestFileField(t *testing.T) {
	for name, want := range map[string]bool{
		"doc": true, "docs[]": true, "a[b][c]": true, "a[b][]": true,
		"a[": false, "a]": false, "a[b]c": false, "a[b]c[d]": false, "a[[b]]": false, "a[b]&c[d]=1": false,
	} {
		if got := fileField(name); got != want {
			t.Errorf("fileField(%q) = %v, want %v", name, got, want)
		}
	}
}
