package phpext

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
)

// Limits bound what an archive may unpack to.
type Limits struct {
	Files int   // entries
	Bytes int64 // all files together
	File  int64 // one file
}

// DefaultLimits are far above an extension's source: MongoDB's, with the C
// libraries it bundles, is about 4,000 files and 60 MB.
var DefaultLimits = Limits{Files: 20000, Bytes: 512 << 20, File: 128 << 20}

// entry is a file or a directory of an archive, as it is unpacked.
type entry struct {
	name string // slash-separated, relative
	dir  bool
	exec bool
	size int64
	zf   *zip.File // the file of a .zip; a .tgz is read again in order
}

// Unpack writes the files and directories of the archive at file, a .tgz or
// a .zip (told by its first bytes), into dir, which must be empty. It goes
// through an os.Root of dir, so no path leaves it, and it refuses a link of
// any kind, a device, a name twice, and an archive past lim. When every
// entry is inside one directory, that directory is left out (GitHub's
// archives have one, named after the commit). It returns the files it
// wrote, with slashes, sorted.
func Unpack(file, dir string, lim Limits) ([]string, error) {
	files, err := unpack(file, dir, lim)
	if err != nil {
		return nil, fmt.Errorf("unpack %s: %w", file, err)
	}
	return files, nil
}

func unpack(file, dir string, lim Limits) ([]string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if names, err := fs.ReadDir(root.FS(), "."); err != nil || len(names) > 0 {
		return nil, fmt.Errorf("the folder %s is not empty", dir)
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	head := make([]byte, 4)
	if _, err := io.ReadFull(f, head); err != nil {
		return nil, errors.New("not an archive")
	}
	w := writer{root: root, lim: lim}
	switch {
	case bytes.HasPrefix(head, []byte("PK\x03\x04")):
		err = w.zip(f)
	case bytes.HasPrefix(head, []byte{0x1f, 0x8b}):
		err = w.tarGz(file)
	default:
		err = errors.New("neither a .tgz nor a .zip")
	}
	sort.Strings(w.files)
	return w.files, err
}

// writer writes the entries of one archive under root.
type writer struct {
	root  *os.Root
	lim   Limits
	strip string
	total int64
	files []string
}

func (w *writer) zip(f *os.File) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	z, err := zip.NewReader(f, st.Size())
	if err != nil {
		return err
	}
	if len(z.File) > w.lim.Files {
		return fmt.Errorf("more than %d entries", w.lim.Files)
	}
	entries := make([]entry, 0, len(z.File))
	var total int64
	for _, zf := range z.File {
		e, err := zipEntry(zf, w.lim)
		if err != nil {
			return err
		}
		if total += e.size; total > w.lim.Bytes {
			return fmt.Errorf("more than %d bytes", w.lim.Bytes)
		}
		entries = append(entries, e)
	}
	w.strip = commonDir(entries)
	for _, e := range entries {
		if err := w.write(e, nil); err != nil {
			return err
		}
	}
	return nil
}

func zipEntry(zf *zip.File, lim Limits) (entry, error) {
	name, err := clean(zf.Name)
	if err != nil {
		return entry{}, err
	}
	mode := zf.Mode()
	switch {
	case mode.IsDir():
		return entry{name: name, dir: true}, nil
	case !mode.IsRegular():
		return entry{}, fmt.Errorf("entry %q: a link or a special file, which a source does not need", zf.Name)
	case zf.UncompressedSize64 > uint64(lim.File):
		return entry{}, fmt.Errorf("entry %q: more than %d bytes", zf.Name, lim.File)
	}
	return entry{name: name, exec: mode&0o111 != 0, size: int64(zf.UncompressedSize64), zf: zf}, nil
}

// tarGz reads a .tgz twice: a tar is read in order, and which directory to
// leave out is known once every name is. The first time writes nothing and
// already refuses an archive past the limits, by what its entries say of
// their sizes.
func (w *writer) tarGz(file string) error {
	var entries []entry
	var total int64
	err := walkTar(file, w.lim, func(h *tar.Header, _ io.Reader) error {
		e, skip, err := tarEntry(h, w.lim)
		if err != nil || skip {
			return err
		}
		if len(entries) >= w.lim.Files {
			return fmt.Errorf("more than %d entries", w.lim.Files)
		}
		if total += e.size; total > w.lim.Bytes {
			return fmt.Errorf("more than %d bytes", w.lim.Bytes)
		}
		entries = append(entries, e)
		return nil
	})
	if err != nil {
		return err
	}
	w.strip = commonDir(entries)
	i := 0
	return walkTar(file, w.lim, func(h *tar.Header, r io.Reader) error {
		e, skip, err := tarEntry(h, w.lim)
		if err != nil || skip {
			return err
		}
		if i >= len(entries) || entries[i].name != e.name {
			return errors.New("the archive changed while it was read")
		}
		i++
		return w.write(e, r)
	})
}

func tarEntry(h *tar.Header, lim Limits) (e entry, skip bool, err error) {
	switch h.Typeflag {
	case tar.TypeXGlobalHeader, tar.TypeXHeader:
		return entry{}, true, nil // pax metadata (git archive writes one)
	}
	name, err := clean(h.Name)
	if err != nil {
		return entry{}, false, err
	}
	switch h.Typeflag {
	case tar.TypeDir:
		return entry{name: name, dir: true}, false, nil
	case tar.TypeReg:
		if h.Size > lim.File {
			return entry{}, false, fmt.Errorf("entry %q: more than %d bytes", h.Name, lim.File)
		}
		return entry{name: name, exec: h.Mode&0o111 != 0, size: h.Size}, false, nil
	}
	return entry{}, false, fmt.Errorf("entry %q: a link or a special file, which a source does not need", h.Name)
}

// write makes e under the root: its bytes are r's, or its zip file's.
func (w *writer) write(e entry, r io.Reader) error {
	name := strings.TrimPrefix(e.name, w.strip)
	if name == "" || name == strings.TrimSuffix(w.strip, "/") {
		return nil
	}
	if e.dir {
		return w.root.MkdirAll(name, 0o755)
	}
	if w.total += e.size; w.total > w.lim.Bytes {
		return fmt.Errorf("more than %d bytes", w.lim.Bytes)
	}
	if parent := path.Dir(name); parent != "." {
		if err := w.root.MkdirAll(parent, 0o755); err != nil {
			return err
		}
	}
	mode := os.FileMode(0o644)
	if e.exec {
		mode = 0o755
	}
	// O_EXCL: a name twice is refused, and so is a link put there before.
	out, err := w.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if r == nil {
		rc, err := e.zf.Open()
		if err != nil {
			out.Close()
			return err
		}
		defer rc.Close()
		r = rc
	}
	n, err := io.Copy(out, io.LimitReader(r, e.size+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != e.size {
		err = fmt.Errorf("entry %q: its size is not the one it says", e.name)
	}
	if err != nil {
		return err
	}
	w.files = append(w.files, name)
	return nil
}

// commonDir is "dir/" when every entry is inside dir, else "".
func commonDir(entries []entry) string {
	first := ""
	for _, e := range entries {
		top, _, inside := strings.Cut(e.name, "/")
		if !inside && !e.dir {
			return "" // a file at the top
		}
		if first == "" {
			first = top
		} else if top != first {
			return ""
		}
	}
	if first == "" {
		return ""
	}
	return first + "/"
}

// clean checks a name of an archive: relative, without . or .. parts, and
// with no backslash or NUL.
func clean(name string) (string, error) {
	n := strings.TrimPrefix(name, "./")
	n = strings.TrimSuffix(n, "/")
	if n == "" || n != path.Clean(n) || !isLocal(n) || strings.ContainsAny(n, "\\\x00") {
		return "", fmt.Errorf("entry %q: not a plain relative path", name)
	}
	return n, nil
}

// What a tar has around its files, for the bound on what is decompressed:
// for each entry a header, the padding of its file and a pax header of an
// ordinary size, and once the archive's own headers and its end.
const (
	tarAroundEntry = 4096
	tarAroundAll   = 1 << 20
)

// capped reads up to left bytes of r, and fails past them.
type capped struct {
	r    io.Reader
	left int64
}

func (c *capped) Read(p []byte) (int, error) {
	if c.left <= 0 {
		return 0, errors.New("more decompressed bytes than its files and their headers can be")
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	return n, err
}

// walkTar calls each for every entry of the .tgz at file. What it
// decompresses is bounded by lim, whatever the entries are: the tar reader
// takes pax headers in by itself, any number of them, and a few bytes of
// gzip are megabytes of them.
func walkTar(file string, lim Limits, each func(*tar.Header, io.Reader) error) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(bufio.NewReader(f))
	if err != nil {
		return err
	}
	tr := tar.NewReader(&capped{r: gz, left: lim.Bytes + int64(lim.Files)*tarAroundEntry + tarAroundAll})
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := each(h, tr); err != nil {
			return err
		}
	}
}
