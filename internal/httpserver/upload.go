package httpserver

import (
	"bytes"
	"errors"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"os"
	"strconv"
	"strings"
	"sync"
)

// PHP's upload error codes (UPLOAD_ERR_*).
const (
	uploadOK       = 0
	uploadIniSize  = 1
	uploadFormSize = 2
	uploadNoFile   = 4
	uploadCantWrt  = 7
)

var errTooManyParts = errors.New("multipart body with too many parts")

// formField is one non-file part, in request order, so PHP can rebuild
// $_POST with its own bracket rules ("tags[]", "a[b]").
type formField [2]string

// uploadedFile is one file part, written to a temporary file that Go removes
// after the request (unless PHP moved it away).
type uploadedFile struct {
	Field    string `json:"field"`
	Name     string `json:"name"`
	FullPath string `json:"full_path"`
	Type     string `json:"type"`
	Size     int64  `json:"size"`
	TmpName  string `json:"tmp_name"`
	Error    int    `json:"error"`
}

type multipartForm struct {
	fields []formField
	files  []uploadedFile
}

// cleanup removes the temporary files that are still there.
func (f *multipartForm) cleanup() {
	for _, u := range f.files {
		if u.TmpName != "" {
			written.Delete(u.TmpName)
			_ = os.Remove(u.TmpName)
		}
	}
}

// written has the temporary file of each upload of a request in flight, by
// the name that PHP is told.
var written sync.Map

// WroteUpload reports whether name is the temporary file of an upload that
// this process wrote for a request that is still in flight. It is what
// PHP's move_uploaded_file() moves from wherever the server keeps its
// uploads, as PHP moves a file of its own list, and like that list no PHP
// code can add to it.
func WroteUpload(name string) bool {
	_, ok := written.Load(name)
	return ok
}

// parseMultipart reads a multipart/form-data body like PHP's rfc1867 handler,
// within php.ini's limits: fields stay strings, files go to temporary files
// in the server's own directory.
func (t *intake) parseMultipart(body []byte, contentType string) (*multipartForm, error) {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil, err
	}
	boundary := params["boundary"]
	if boundary == "" {
		return nil, errors.New("multipart body without a boundary")
	}
	form := &multipartForm{}
	kept, formMax := 0, int64(0)
	r := multipart.NewReader(bytes.NewReader(body), boundary)
	for parts := 0; ; parts++ {
		part, err := r.NextRawPart()
		if errors.Is(err, io.EOF) {
			return form, nil
		}
		if err == nil && parts >= t.maxParts() {
			err = errTooManyParts
		}
		if err != nil {
			form.cleanup()
			return nil, err
		}
		_, disp, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		name := disp["name"]
		if err != nil || name == "" {
			continue
		}
		filename, isFile := disp["filename"]
		if !isFile {
			isMax := strings.EqualFold(name, "MAX_FILE_SIZE")
			full := len(form.fields) >= t.MaxInputVars
			if full && !isMax {
				continue // PHP leaves the fields past max_input_vars out
			}
			v, err := io.ReadAll(part)
			if err != nil {
				form.cleanup()
				return nil, err
			}
			if isMax {
				formMax = leadingInt(string(v))
			}
			if full {
				continue
			}
			form.fields = append(form.fields, formField{name, string(v)})
			continue
		}
		// max_file_uploads counts the files, not the fields that were left
		// empty: those are bounded by the number of parts.
		if !t.FileUploads || kept >= t.MaxFileUploads || !fileField(name) {
			continue
		}
		u := uploadedFile{Field: name, Name: baseName(filename), FullPath: filename}
		if filename == "" {
			u.Error = uploadNoFile
		} else {
			kept++
			u.TmpName, u.Size, u.Error = t.keep(part, formMax)
		}
		if u.Error == uploadOK { // PHP names no type of what it did not keep, and leaves parameters out
			u.Type, _, _ = strings.Cut(part.Header.Get("Content-Type"), ";")
		}
		form.files = append(form.files, u)
	}
}

// leadingInt is the number a string begins with, as strtoll() reads one:
// 0 for none, and the nearest there is for one that is too large.
func leadingInt(s string) int64 {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	end := 0
	for end < len(s) && (s[end] >= '0' && s[end] <= '9' || end == 0 && (s[end] == '-' || s[end] == '+')) {
		end++
	}
	n, _ := strconv.ParseInt(s[:end], 10, 64)
	return n
}

// keep writes an uploaded file to a temporary one and returns its name,
// its size and PHP's error code for it. formMax is the form's own
// MAX_FILE_SIZE, 0 for none.
func (t *intake) keep(part io.Reader, formMax int64) (name string, size int64, code int) {
	dir, err := t.uploads.get()
	if err != nil {
		return "", 0, uploadCantWrt
	}
	tmp, err := os.CreateTemp(dir, "cairo-upload-")
	if err != nil {
		return "", 0, uploadCantWrt
	}
	limit, over := t.UploadMaxFilesize, uploadIniSize
	if limit <= 0 {
		limit = math.MaxInt64 - 1
	}
	if formMax != 0 && formMax < limit {
		limit, over = max(formMax, 0), uploadFormSize
	}
	size, err = io.Copy(tmp, io.LimitReader(part, limit+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		code = uploadCantWrt
	case size > limit:
		code = over
	default:
		written.Store(tmp.Name(), struct{}{})
		return tmp.Name(), size, uploadOK
	}
	_ = os.Remove(tmp.Name())
	return "", 0, code
}

// fileField reports whether PHP takes a file under this field name. Its
// rfc1867 handler never repairs one: brackets must pair up, and nothing
// but another bracket may follow a closing one ("a", "a[]", "a[b][c]").
// What it skips never reaches PHP here either, so no code of an app or of
// Cairo has to make sense of such a name.
func fileField(name string) bool {
	open := 0
	for i := 0; i < len(name); i++ {
		switch name[i] {
		case '[':
			open++
		case ']':
			open--
			if open < 0 || i+1 < len(name) && name[i+1] != '[' {
				return false
			}
		}
	}
	return open == 0
}

// baseName is the file name without any client-supplied directories, as PHP
// reports it in $_FILES[...]['name'].
func baseName(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}
