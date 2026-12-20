package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/cairophp/cairo/phpext"
)

// fetcher puts the source of each extension under out, checked.
type fetcher struct {
	ctx        context.Context
	client     *http.Client
	out        string
	lockDir    string
	phpArchive string // PHP's own source, as the image keeps it
	phpSum     string
	phpVersion string
	php        phpext.Version
}

func fetchCommand(args []string) error {
	var lock, out, builtin string
	var strict bool
	f := fetcher{client: phpext.Client()}
	err := flags("fetch", args, func(fs *flag.FlagSet) {
		fs.StringVar(&lock, "lock", "", "the app's cairo.lock")
		fs.StringVar(&out, "out", "", "where the sources go (a new folder)")
		fs.StringVar(&builtin, "builtin", "", "the modules the binary has, one a line (php -m of a build without extensions)")
		fs.StringVar(&f.phpArchive, "php-archive", "", "the archive of PHP's source, for PHP's own extensions")
		fs.StringVar(&f.phpSum, "php-sha256", "", "its SHA-256")
		fs.BoolVar(&strict, "strict", false, "fail on a known vulnerability, or when the advisories cannot be read")
	}, &lock, &out)
	if err != nil {
		return err
	}
	exts, err := readLock(lock)
	if err != nil {
		return err
	}
	if f.phpVersion, f.php, err = phpVersion(); err != nil {
		return err
	}
	if err := refuseBuiltIn(exts, builtin); err != nil {
		return err
	}
	if err := os.Mkdir(out, 0o755); err != nil {
		return err
	}
	f.out, f.lockDir = out, filepath.Dir(lock)
	var cancel context.CancelFunc
	f.ctx, cancel = context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	for _, e := range exts {
		if err := f.fetch(e); err != nil {
			return fmt.Errorf("extension %s: %w", e.Name, err)
		}
		fmt.Fprintf(os.Stderr, "cairo-ext: %s: %s, checked\n", e.Name, describe(e))
	}
	return advise(f.ctx, exts, strict)
}

// refuseBuiltIn refuses an extension that the binary has already: PHP
// would refuse to start with the name twice.
func refuseBuiltIn(exts []phpext.Extension, file string) error {
	if file == "" {
		return nil
	}
	have, err := readModules(file)
	if err != nil {
		return err
	}
	for _, e := range exts {
		if have[strings.ToLower(e.Name)] {
			return fmt.Errorf("extension %s: the binary has it already", e.Name)
		}
	}
	return nil
}

// readModules reads a list of modules, as php -m writes one.
func readModules(file string) (map[string]bool, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseModules(f)
}

func parseModules(r io.Reader) (map[string]bool, error) {
	mods := map[string]bool{}
	scan := bufio.NewScanner(io.LimitReader(r, 1<<20))
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		if line == "" || strings.HasPrefix(line, "[") {
			continue
		}
		mods[strings.ToLower(line)] = true
	}
	return mods, scan.Err()
}

func describe(e phpext.Extension) string {
	switch e.Kind() {
	case phpext.PECL:
		return "PECL " + e.PECL + " sha256:" + e.SHA256
	case phpext.PIE:
		return "PIE " + e.PIE + " " + e.Version + " commit " + e.Commit + " files " + e.Files
	case phpext.Path:
		return "the app's folder " + e.Path
	}
	return "PHP's own"
}

func (f fetcher) fetch(e phpext.Extension) error {
	dir := filepath.Join(f.out, strings.ToLower(e.Name))
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	switch e.Kind() {
	case phpext.PECL:
		return f.download(phpext.PECLURL(e.PECL), dir, e.SHA256, func([]string) error {
			return refuseZendPECL(dir)
		})
	case phpext.PIE:
		return f.download(e.URL, dir, "", func(files []string) error {
			got, err := phpext.FilesHash(dir, files)
			if err != nil {
				return err
			}
			if got != e.Files {
				return fmt.Errorf("the files of commit %s hash to %s, and cairo.lock pins %s", e.Commit, got, e.Files)
			}
			return checkMeta(e, dir, f.php)
		})
	case phpext.Path:
		return phpext.CopyFolder(f.lockDir, e.Path, dir, nil)
	}
	return f.phpOwn(e, dir)
}

// download fetches u and unpacks it into dir. An archive that is pinned by
// its SHA-256 (sum) is compared before anything parses it, and check judges
// the files it unpacked to before anything else reads them.
func (f fetcher) download(u, dir, sum string, check func(files []string) error) error {
	tmp, err := os.MkdirTemp(f.out, ".download-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	archive := filepath.Join(tmp, "archive")
	got, err := phpext.Fetch(f.ctx, f.client, u, archive)
	if err != nil {
		return err
	}
	if sum != "" && got != sum {
		return fmt.Errorf("the archive has SHA-256 %s, and cairo.lock pins %s", got, sum)
	}
	files, err := phpext.Unpack(archive, dir, phpext.DefaultLimits)
	if err != nil {
		return err
	}
	return check(files)
}

// refuseZendPECL refuses a PECL package whose package.xml says it is a
// Zend extension (zendextsrcrelease, Xdebug's), before it is compiled: the
// build would refuse its objects anyway (moduleEntry).
func refuseZendPECL(dir string) error {
	f, err := os.Open(filepath.Join(dir, "package.xml"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	head, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return err
	}
	if bytes.Contains(head, []byte("<zendextsrcrelease")) {
		return errors.New(zendRefused)
	}
	return nil
}

// checkMeta applies PIE's metadata, from the composer.json of the pinned
// source, where it has one: Packagist's copy was checked when it was
// pinned, this one is the commit's own.
func checkMeta(e phpext.Extension, dir string, php phpext.Version) error {
	meta, err := phpext.ReadMeta(os.DirFS(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil // a release's archive of the source may have none
	}
	if err != nil {
		return err
	}
	if err := meta.Check(php); err != nil {
		return err
	}
	if !strings.EqualFold(meta.Extension(), e.Name) {
		return fmt.Errorf("the package's extension is %s, not %s", meta.Extension(), e.Name)
	}
	return nil
}

// phpOwn takes ext/NAME out of the archive of PHP's source.
func (f fetcher) phpOwn(e phpext.Extension, dir string) error {
	if f.phpArchive == "" {
		return errors.New("one of PHP's own extensions needs PHP's source (-php-archive)")
	}
	sum, err := fileSum(f.phpArchive)
	if err != nil {
		return err
	}
	if sum != f.phpSum {
		return fmt.Errorf("%s has SHA-256 %s, expected %s", f.phpArchive, sum, f.phpSum)
	}
	tmp, err := os.MkdirTemp(f.out, ".php-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	member := "php-" + f.phpVersion + "/ext/" + e.Name
	cmd := exec.Command("tar", "-xJf", f.phpArchive, "-C", tmp, member)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("PHP %s has no extension %s (%v: %s)", f.phpVersion, e.Name, err, strings.TrimSpace(string(out)))
	}
	if err := os.Remove(dir); err != nil {
		return err
	}
	return os.Rename(filepath.Join(tmp, filepath.FromSlash(member)), dir)
}

func fileSum(file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// advisoriesURL is Packagist's, and a test's own server in the tests.
var advisoriesURL = phpext.AdvisoriesURL

// advise reports the advisories of the PIE packages' versions; strict makes
// one that applies, one whose versions cannot be read (it may apply), or
// advisories that could not be asked for, fail the build.
func advise(ctx context.Context, exts []phpext.Extension, strict bool) error {
	versions := map[string]string{}
	for _, e := range exts {
		if e.Kind() == phpext.PIE {
			versions[e.PIE] = e.Version
		}
	}
	if len(versions) == 0 {
		return nil
	}
	found, err := phpext.Advisories(ctx, &http.Client{Timeout: time.Minute}, advisoriesURL, versions)
	if err != nil {
		if strict {
			return fmt.Errorf("%w: nothing is built (--strict)", err)
		}
		fmt.Fprintf(os.Stderr, "cairo-ext: %v; the build goes on (--strict would stop it)\n", err)
		return nil
	}
	unread := 0
	for _, a := range found {
		if a.Unread {
			unread++
			fmt.Fprintf(os.Stderr, "cairo-ext: %s %s: advisory %s names its versions as %q, which cannot be read here: it may apply (%s) %s\n",
				a.Package, versions[a.Package], a.ID, a.Affected, a.Title, a.Link)
			continue
		}
		fmt.Fprintf(os.Stderr, "cairo-ext: %s %s: %s (%s, %s) %s\n", a.Package, versions[a.Package], a.Title, a.Severity, a.ID, a.Link)
	}
	what := fmt.Sprintf("%d known vulnerabilities in the versions pinned", len(found)-unread)
	if unread > 0 {
		what += fmt.Sprintf(" and %d advisories that could not be read", unread)
	}
	switch {
	case len(found) == 0:
		return nil
	case strict:
		return fmt.Errorf("%s: nothing is built (--strict)", what)
	}
	fmt.Fprintf(os.Stderr, "cairo-ext: %s, above; the build goes on (--strict would stop it)\n", what)
	return nil
}
