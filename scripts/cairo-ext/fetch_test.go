package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cairophp/cairo/phpext"
)

// to sends every request to srv, whatever host it names.
type to struct{ srv *httptest.Server }

func (t to) RoundTrip(req *http.Request) (*http.Response, error) {
	u, _ := url.Parse(t.srv.URL)
	r := req.Clone(req.Context())
	r.URL.Scheme, r.URL.Host = u.Scheme, u.Host
	return http.DefaultTransport.RoundTrip(r)
}

// A pinned archive is compared before anything parses it: what a server
// sent in its place is never unpacked.
func TestDownloadComparesTheSumFirst(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("no archive at all"))
	}))
	defer srv.Close()
	client := phpext.Client()
	client.Transport = to{srv}
	f := fetcher{ctx: context.Background(), client: client, out: t.TempDir()}
	dir := filepath.Join(f.out, "psr")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	checked := false
	err := f.download(phpext.PECLURL("psr-1.2.0"), dir, strings.Repeat("0", 64), func([]string) error {
		checked = true
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "and cairo.lock pins 0000") {
		t.Fatalf("got %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 || checked {
		t.Error("an archive that is not the pinned one was unpacked")
	}
}

func TestRefuseZendPECL(t *testing.T) {
	for xml, refused := range map[string]bool{
		`<package><zendextsrcrelease/></package>`:                              true,
		`<package><extsrcrelease><configureoption/></extsrcrelease></package>`: false,
		"": false,
	} {
		dir := t.TempDir()
		if xml != "" {
			write(t, filepath.Join(dir, "package.xml"), xml)
		}
		err := refuseZendPECL(dir)
		if (err != nil) != refused {
			t.Errorf("%q: %v", xml, err)
		}
	}
}

// An extension whose objects define a Zend extension's entry is refused,
// whatever its source said of itself.
func TestModuleEntryRefusesZend(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "z.c")
	write(t, src, "struct e { int a; };\nstruct e zend_extension_entry = {1};\nstruct e z_module_entry = {2};\n")
	obj := filepath.Join(dir, "z.o")
	archive := filepath.Join(dir, "libz.a")
	for _, args := range [][]string{{"cc", "-c", src, "-o", obj}, {"ar", "rcs", archive, obj}} {
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
	}
	if _, err := moduleEntry(archive, "z"); err == nil || !strings.Contains(err.Error(), "Zend extension") {
		t.Errorf("got %v", err)
	}
}
