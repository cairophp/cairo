package phpext

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// MaxArchive bounds a download: an extension's source is a few MB.
const MaxArchive = 256 << 20

// Client fetches sources: HTTPS to SourceHosts alone, the redirects as well,
// with a deadline for each request.
func Client() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("more than 5 redirects")
			}
			return CheckURL(req.URL.String())
		},
	}
}

// PECLURL is where pecl.php.net serves a package's archive (name-version).
func PECLURL(pkg string) string {
	return "https://pecl.php.net/get/" + pkg + ".tgz"
}

// Fetch downloads u into the new file at file, at most MaxArchive bytes,
// and returns the SHA-256 of what it wrote.
func Fetch(ctx context.Context, client *http.Client, u, file string) (string, error) {
	if err := CheckURL(u); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "cairo-build")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch %s: %w", u, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetch %s: %s", u, resp.Status)
	}
	out, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, sum), io.LimitReader(resp.Body, MaxArchive+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > MaxArchive {
		err = fmt.Errorf("more than %d bytes", MaxArchive)
	}
	if err != nil {
		return "", fmt.Errorf("fetch %s: %w", u, err)
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}
