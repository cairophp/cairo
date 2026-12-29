package httpserver

import (
	"os"
	"sync"
)

// Inputs are php.ini's limits on what a request brings, as PHP read them
// when it declared the server. PHP's own SAPI applies them to a request;
// here Go reads the body and the form before PHP runs, so Go applies them,
// and a setting means what it means under PHP-FPM.
type Inputs struct {
	// PostMaxSize is the largest body, in bytes. 0: no limit of its own.
	PostMaxSize int64 `json:"post_max_size"`
	// FileUploads off: a form's files are left out.
	FileUploads bool `json:"file_uploads"`
	// UploadMaxFilesize is the largest file, in bytes; a larger one has
	// UPLOAD_ERR_INI_SIZE. 0: no limit.
	UploadMaxFilesize int64 `json:"upload_max_filesize"`
	// MaxFileUploads is how many files a form brings; further ones are
	// left out.
	MaxFileUploads int `json:"max_file_uploads"`
	// MaxInputVars is how many fields a form brings; further ones are left
	// out.
	MaxInputVars int `json:"max_input_vars"`
	// MaxParts is how many parts a form has (max_multipart_body_parts); a
	// form with more is refused. Below 0: MaxInputVars and MaxFileUploads
	// together, as PHP has it.
	MaxParts int `json:"max_multipart_body_parts"`
	// UploadTmpDir is where files are kept ("": the system's).
	UploadTmpDir string `json:"upload_tmp_dir"`
}

// defaultInputs are PHP's own defaults, for a declaration that names none
// (a test's).
var defaultInputs = Inputs{PostMaxSize: 8 << 20, FileUploads: true, UploadMaxFilesize: 2 << 20, MaxFileUploads: 20, MaxInputVars: 1000, MaxParts: -1}

func (in Inputs) maxParts() int {
	if in.MaxParts >= 0 {
		return in.MaxParts
	}
	return in.MaxInputVars + in.MaxFileUploads
}

// uploadDir is the directory of a server's uploaded files, made when the
// first one arrives. It is the server's own (0700) and not the shared
// temporary directory: nobody else on the machine can list the files there
// or put one of theirs under a name that PHP takes for an upload.
type uploadDir struct {
	parent string // "": os.TempDir()
	once   sync.Once
	path   string
	err    error
}

func (u *uploadDir) get() (string, error) {
	u.once.Do(func() { u.path, u.err = os.MkdirTemp(u.parent, "cairo-uploads-") })
	return u.path, u.err
}

// RemoveUploads deletes the directory of the uploaded files. It is for when
// the server has stopped and PHP has ended: the code of a request whose
// client left can read its upload until then.
func (s *Server) RemoveUploads() { s.intake.uploads.remove() }

// remove deletes the directory with what is left in it.
func (u *uploadDir) remove() {
	u.once.Do(func() {}) // none is made from now on
	if u.path != "" {
		_ = os.RemoveAll(u.path)
	}
}
