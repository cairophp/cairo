package phpext

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// AdvisoriesURL is Packagist's API of security advisories.
const AdvisoriesURL = "https://packagist.org/api/security-advisories/"

// PackagistURL is where Packagist serves the tagged versions of a package,
// each with the commit it is (its p2 file: PackagistURL + name + ".json").
const PackagistURL = "https://repo.packagist.org/p2/"

// Advisory is a known vulnerability of a package's version.
type Advisory struct {
	Package  string `json:"-"`
	ID       string `json:"advisoryId"`
	Title    string `json:"title"`
	Affected string `json:"affectedVersions"`
	CVE      string `json:"cve"`
	Link     string `json:"link"`
	Severity string `json:"severity"`
	// Unread: nothing says that the advisory leaves the pinned version out
	// (Because says why), so it counts as one that applies until somebody
	// has looked.
	Unread  bool   `json:"-"`
	Because string `json:"-"`
	// Versions are the pinned versions it was judged by: the tags of the
	// pinned commit, or the version a pin names.
	Versions []string `json:"-"`
}

// Line is what a tool writes of the advisory.
func (a Advisory) Line() string {
	if a.Unread {
		return fmt.Sprintf("Advisory %s of %s %s: it may apply. %s %s", a.ID, a.Package, a.Because, a.Title, a.Link)
	}
	return fmt.Sprintf("%s %s: %s (%s, %s) %s", a.Package, strings.Join(a.Versions, ", "), a.Title, a.Severity, a.ID, a.Link)
}

// PackagistClient asks Packagist: HTTPS to its hosts alone, the redirects as
// well, with a deadline for each request.
func PackagistClient() *http.Client {
	return &http.Client{
		Timeout: time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || req.URL.Scheme != "https" || (req.URL.Hostname() != "packagist.org" && req.URL.Hostname() != "repo.packagist.org") {
				return fmt.Errorf("%w: not Packagist's over HTTPS, or the sixth", errRedirect)
			}
			return nil
		},
	}
}

// Advisories asks Packagist (base, AdvisoriesURL outside the tests) for
// the advisories of the PIE packages in versions (package to version) and
// returns those whose affected versions take the version, and those whose
// affected versions cannot be read (Unread): one of those is neither left
// out nor an error that hides the others. A version that cannot be read
// makes every advisory of its package Unread.
func Advisories(ctx context.Context, client *http.Client, base string, versions map[string]string) ([]Advisory, error) {
	if len(versions) == 0 {
		return nil, nil
	}
	pkgs := make([]string, 0, len(versions))
	of := map[string]pinned{}
	for pkg, version := range versions {
		pkgs = append(pkgs, pkg)
		v, err := ParseVersion(version)
		if err != nil {
			of[pkg] = pinned{unknown: fmt.Sprintf("is pinned as version %q, which cannot be read here", version)}
			continue
		}
		of[pkg] = pinned{versions: []Version{v}, names: []string{version}}
	}
	all, err := advisoriesOf(ctx, client, base, pkgs)
	if err != nil {
		return nil, err
	}
	return affecting(all, of), nil
}

// AdvisoriesOf is Advisories for the PIE packages among pins, by the
// tagged versions that Packagist (packagist, PackagistURL outside the
// tests) has for each pinned commit rather than by the version that the
// pin names. It returns the lines to write of a pin whose version is
// another commit's, or whose commit is no tagged version: every advisory of
// such a package is Unread, as is every one of a package whose versions
// could not be read.
func AdvisoriesOf(ctx context.Context, client *http.Client, advisories, packagist string, pins []Extension) ([]Advisory, []string, error) {
	var pkgs []string
	of := map[string]pinned{}
	var notes []string
	for _, e := range pins {
		if e.Kind() != PIE {
			continue
		}
		pkgs = append(pkgs, e.PIE)
		p, note := byCommit(ctx, client, packagist, e)
		of[e.PIE] = p
		if note != "" {
			notes = append(notes, note)
		}
	}
	if len(pkgs) == 0 {
		return nil, nil, nil
	}
	all, err := advisoriesOf(ctx, client, advisories, pkgs)
	if err != nil {
		return nil, notes, err
	}
	return affecting(all, of), notes, nil
}

// pinned is what a package is advised by: its versions (and their names),
// or, when none can be named, why every advisory of it may apply.
type pinned struct {
	versions []Version
	names    []string
	unknown  string
}

// byCommit names the versions that Packagist has for e's commit, and the
// line to write when they are not the version e names.
func byCommit(ctx context.Context, client *http.Client, packagist string, e Extension) (pinned, string) {
	short := e.Commit
	if len(short) > 12 {
		short = short[:12]
	}
	tags, err := tagsOf(ctx, client, packagist, e.PIE)
	if err != nil {
		why := fmt.Sprintf("has no versions that could be read from Packagist (%v)", err)
		return pinned{unknown: why}, fmt.Sprintf("%s %s: every advisory of it may apply", e.PIE, why)
	}
	var names []string
	var versions []Version
	for _, t := range tags {
		if t.Source.Reference != e.Commit && t.Dist.Reference != e.Commit {
			continue
		}
		if v, err := ParseVersion(t.Version); err == nil {
			names = append(names, t.Version)
			versions = append(versions, v)
		}
	}
	switch {
	case len(versions) == 0:
		why := fmt.Sprintf("is pinned at commit %s, which is no tagged version on Packagist", short)
		return pinned{unknown: why}, fmt.Sprintf("%s %s: every advisory of it may apply", e.PIE, why)
	case !named(names, e.Version):
		return pinned{versions: versions, names: names}, fmt.Sprintf("%s: cairo.lock names version %s, but the pinned commit %s is %s on Packagist: its advisories are those of %s",
			e.PIE, e.Version, short, strings.Join(names, ", "), strings.Join(names, ", "))
	}
	return pinned{versions: versions, names: names}, ""
}

// named says whether the pin's version is one of the commit's tags.
func named(tags []string, version string) bool {
	for _, t := range tags {
		if t == version {
			return true
		}
	}
	return false
}

// tag is a tagged version of a package as Packagist has it.
type tag struct {
	Version string `json:"version"`
	Source  struct {
		Reference string `json:"reference"`
	} `json:"source"`
	Dist struct {
		Reference string `json:"reference"`
	} `json:"dist"`
}

// tagsOf reads pkg's tagged versions from Packagist's metadata (its p2
// file, which Composer 2 minifies: each version lists only the keys that
// differ from the one before it, and "__unset" for one it lacks).
func tagsOf(ctx context.Context, client *http.Client, base, pkg string) ([]tag, error) {
	if strings.ContainsAny(pkg, "?#\\") || strings.Contains(pkg, "..") {
		return nil, fmt.Errorf("%q is no package name", pkg)
	}
	u := base + pkg + ".json"
	var body struct {
		Packages map[string][]map[string]json.RawMessage `json:"packages"`
		Minified string                                  `json:"minified"`
	}
	if err := getJSON(ctx, client, u, 32<<20, &body); err != nil {
		return nil, err
	}
	var out []tag
	prev := map[string]json.RawMessage{}
	for _, entry := range body.Packages[pkg] {
		cur := entry
		if body.Minified == "composer/2.0" {
			cur = make(map[string]json.RawMessage, len(prev)+len(entry))
			for k, v := range prev {
				cur[k] = v
			}
			for k, v := range entry {
				if string(v) == `"__unset"` {
					delete(cur, k)
				} else {
					cur[k] = v
				}
			}
			prev = cur
		}
		data, err := json.Marshal(cur)
		if err != nil {
			return nil, err
		}
		var t tag
		if err := json.Unmarshal(data, &t); err != nil {
			return nil, fmt.Errorf("Packagist's versions of %s: %w", pkg, err)
		}
		out = append(out, t)
	}
	return out, nil
}

func advisoriesOf(ctx context.Context, client *http.Client, base string, pkgs []string) (map[string][]Advisory, error) {
	q := url.Values{}
	for _, pkg := range pkgs {
		q.Add("packages[]", pkg)
	}
	var body struct {
		Advisories map[string][]Advisory `json:"advisories"`
	}
	if err := getJSON(ctx, client, base+"?"+q.Encode(), 16<<20, &body); err != nil {
		return nil, fmt.Errorf("security advisories: %w", err)
	}
	return body.Advisories, nil
}

func getJSON(ctx context.Context, client *http.Client, u string, max int64, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "cairo-build")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s", resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, max)).Decode(into)
}

func affecting(all map[string][]Advisory, of map[string]pinned) []Advisory {
	var found []Advisory
	for pkg, list := range all {
		p, asked := of[pkg]
		if !asked {
			continue
		}
		for _, a := range list {
			a.Package = pkg
			if p.unknown != "" {
				a.Unread, a.Because = true, p.unknown
				found = append(found, a)
				continue
			}
			c, err := ParseConstraint(a.Affected)
			if err != nil {
				a.Unread, a.Because = true, fmt.Sprintf("names its versions as %q, which cannot be read here", a.Affected)
				found = append(found, a)
				continue
			}
			for _, v := range p.versions {
				if c.Allows(v) {
					a.Versions = p.names
					found = append(found, a)
					break
				}
			}
		}
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].Package != found[j].Package {
			return found[i].Package < found[j].Package
		}
		return found[i].ID < found[j].ID
	})
	return found
}
