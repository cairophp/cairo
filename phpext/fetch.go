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

// A download that failed in a way that may pass is tried again, retryPause
// apart, retries times, as the build scripts' curl does (--retry 5
// --retry-delay 2): pecl.php.net answers 500 now and then.
var (
	retries    = 5
	retryPause = 2 * time.Second
)

// errRedirect is a redirect that Client does not follow, which no other try
// would follow either.
var errRedirect = errors.New("redirect refused")

// Client fetches sources: HTTPS to SourceHosts alone, the redirects as well,
// with a deadline for each request.
func Client() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("%w: more than 5", errRedirect)
			}
			if err := CheckURL(req.URL.String()); err != nil {
				return fmt.Errorf("%w: %w", errRedirect, err)
			}
			return nil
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
	for try := 0; ; try++ {
		sum, err := fetch(ctx, client, u, file)
		var p passing
		if !errors.As(err, &p) || try == retries {
			return sum, err
		}
		select {
		case <-ctx.Done():
			return "", err
		case <-time.After(retryPause):
		}
	}
}

// passing is a failure that may pass: the network, or a server that is busy
// or failing (408, 429, 5xx).
type passing struct{ error }

func (p passing) Unwrap() error { return p.error }

// fetch is one try of Fetch. It leaves no file when it fails, so that the
// next try can make it again.
func fetch(ctx context.Context, client *http.Client, u, file string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "cairo-build")
	resp, err := client.Do(req)
	if err != nil {
		return "", mayPass(ctx, fmt.Errorf("fetch %s: %w", u, err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("fetch %s: %s", u, resp.Status)
		if c := resp.StatusCode; c >= 500 || c == http.StatusRequestTimeout || c == http.StatusTooManyRequests {
			return "", passing{err}
		}
		return "", err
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
	switch {
	case err != nil:
		os.Remove(file)
		return "", mayPass(ctx, fmt.Errorf("fetch %s: %w", u, err))
	case n > MaxArchive:
		os.Remove(file)
		return "", fmt.Errorf("fetch %s: more than %d bytes", u, MaxArchive)
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// mayPass marks err as a failure that may pass, unless ctx has ended, Client
// refused a redirect, or the try ran out of its time, which another try would
// wait for again.
func mayPass(ctx context.Context, err error) error {
	var t interface{ Timeout() bool }
	if ctx.Err() != nil || errors.Is(err, errRedirect) || errors.As(err, &t) && t.Timeout() {
		return err
	}
	return passing{err}
}
