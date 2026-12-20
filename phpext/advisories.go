package phpext

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
)

// AdvisoriesURL is Packagist's API of security advisories.
const AdvisoriesURL = "https://packagist.org/api/security-advisories/"

// Advisory is a known vulnerability of a package's version.
type Advisory struct {
	Package  string `json:"-"`
	ID       string `json:"advisoryId"`
	Title    string `json:"title"`
	Affected string `json:"affectedVersions"`
	CVE      string `json:"cve"`
	Link     string `json:"link"`
	Severity string `json:"severity"`
	// Unread: the affected versions are in a form that phpext does not
	// read, so nothing says that the advisory leaves the version out. It
	// counts as one that applies until somebody has looked.
	Unread bool `json:"-"`
}

// Advisories asks Packagist (base, AdvisoriesURL outside the tests) for
// the advisories of the PIE packages in versions (package to version) and
// returns those whose affected versions take the version, and those whose
// affected versions cannot be read (Unread): one of those is neither left
// out nor an error that hides the others.
func Advisories(ctx context.Context, client *http.Client, base string, versions map[string]string) ([]Advisory, error) {
	if len(versions) == 0 {
		return nil, nil
	}
	q := url.Values{}
	for pkg := range versions {
		q.Add("packages[]", pkg)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "cairo-build")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("security advisories: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("security advisories: %s", resp.Status)
	}
	var body struct {
		Advisories map[string][]Advisory `json:"advisories"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("security advisories: %w", err)
	}
	return affecting(body.Advisories, versions)
}

func affecting(all map[string][]Advisory, versions map[string]string) ([]Advisory, error) {
	var found []Advisory
	for pkg, list := range all {
		version, asked := versions[pkg]
		if !asked {
			continue
		}
		v, err := ParseVersion(version)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pkg, err)
		}
		for _, a := range list {
			c, err := ParseConstraint(a.Affected)
			if a.Unread = err != nil; a.Unread || c.Allows(v) {
				a.Package = pkg
				found = append(found, a)
			}
		}
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].Package != found[j].Package {
			return found[i].Package < found[j].Package
		}
		return found[i].ID < found[j].ID
	})
	return found, nil
}
