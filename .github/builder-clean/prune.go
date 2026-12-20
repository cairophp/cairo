package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

// pace is the time between two deletions: GitHub bounds the changes a
// token makes in a minute.
var pace = time.Second

// young is the age below which a version is left alone: a release pushes
// the images of an index before the index and its tag.
const young = 24 * time.Hour

// version is a version of the package as GitHub's API lists it: one
// manifest, by its digest.
type version struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	Metadata  struct {
		Container struct {
			Tags []string `json:"tags"`
		} `json:"container"`
	} `json:"metadata"`
}

// pruned is what became of one untagged version.
type pruned struct {
	ID     int64  `json:"id"`
	Digest string `json:"digest"`
	Action string `json:"action"`
}

// prune deletes (del) or lists the versions of the package that no tag
// uses: the manifests the tags pointed at before they were cleaned, with
// their images and attestations. A version stays when a tag reaches it
// (an index, its images and attestations), when it refers to one that a
// tag reaches (an attestation, by its subject), or when it is young.
// Anything it cannot read about a version keeps it. Afterwards every tag
// is walked again, which fails if one lost a manifest.
func prune(repo, api string, del bool, report string) error {
	src, err := name.NewRepository(repo)
	if err != nil {
		return err
	}
	org, pkg, ok := strings.Cut(src.RepositoryStr(), "/")
	if !ok || strings.Contains(pkg, "/") {
		return fmt.Errorf("%s: want a repository of the form registry/org/package", repo)
	}
	opts := []remote.Option{remote.WithAuth(auth())}
	keep, err := reachable(src, opts)
	if err != nil {
		return err
	}
	gh := ghAPI{base: api + "/orgs/" + url.PathEscape(org) + "/packages/container/" + url.PathEscape(pkg) + "/versions", token: os.Getenv("REGISTRY_TOKEN")}
	versions, err := gh.list()
	if err != nil {
		return err
	}
	out, gone := sortOut(src, versions, keep, opts)
	for i, v := range gone {
		r := pruned{ID: v.ID, Digest: v.Name, Action: "would delete"}
		if del {
			if i > 0 {
				time.Sleep(pace)
			}
			if err := gh.remove(v.ID); err != nil {
				out = append(out, pruned{ID: v.ID, Digest: v.Name, Action: "failed: " + err.Error()})
				return errors.Join(err, write(report, out))
			}
			r.Action = "deleted"
		}
		out = append(out, r)
	}
	for k := range keep {
		log.Printf("DEBUG keep %s", k)
	}
	for _, v := range versions {
		log.Printf("DEBUG ver %d %s %v", v.ID, v.Name, v.Metadata.Container.Tags)
	}
	log.Printf("%d versions, %d used by a tag, %d untagged: %d to delete", len(versions), len(keep), len(out), len(gone))
	if err := write(report, out); err != nil {
		return err
	}
	if _, err := reachable(src, opts); err != nil {
		return fmt.Errorf("a tag after the deletions: %w", err)
	}
	return nil
}

// sortOut splits the untagged versions that no tag reaches into those
// kept (with why) and those to delete, indexes first: an image goes after
// the index that named it.
func sortOut(src name.Repository, versions []version, keep map[string]bool, opts []remote.Option) ([]pruned, []version) {
	var out []pruned
	var gone []version
	index := map[int64]bool{}
	cutoff := time.Now().Add(-young)
	for _, v := range versions {
		if len(v.Metadata.Container.Tags) > 0 || keep[v.Name] {
			continue
		}
		if v.CreatedAt.After(cutoff) {
			out = append(out, pruned{ID: v.ID, Digest: v.Name, Action: "kept: less than a day old"})
			continue
		}
		subject, isIndex, err := look(src, v.Name, opts)
		switch {
		case err != nil:
			out = append(out, pruned{ID: v.ID, Digest: v.Name, Action: "kept: " + err.Error()})
		case keep[subject]:
			out = append(out, pruned{ID: v.ID, Digest: v.Name, Action: "kept: refers to " + subject})
		default:
			index[v.ID] = isIndex
			gone = append(gone, v)
		}
	}
	sort.SliceStable(gone, func(i, j int) bool { return index[gone[i].ID] && !index[gone[j].ID] })
	return out, gone
}

// reachable is every manifest a tag reaches: the tagged one and, for an
// index, its images and attestations, each of which must be there.
func reachable(src name.Repository, opts []remote.Option) (map[string]bool, error) {
	tags, err := remote.List(src, opts...)
	if err != nil {
		return nil, err
	}
	keep := map[string]bool{}
	var walk func(ref name.Reference) error
	walk = func(ref name.Reference) error {
		desc, err := remote.Get(ref, opts...)
		if err != nil {
			return err
		}
		keep[desc.Digest.String()] = true
		if !desc.MediaType.IsIndex() {
			return nil
		}
		var idx v1.IndexManifest
		if err := json.Unmarshal(desc.Manifest, &idx); err != nil {
			return err
		}
		for _, m := range idx.Manifests {
			d := m.Digest.String()
			switch {
			case keep[d]:
			case m.MediaType.IsIndex():
				err = walk(src.Digest(d))
			default:
				_, err = remote.Head(src.Digest(d), opts...)
				keep[d] = err == nil
			}
			if err != nil {
				return fmt.Errorf("%s: %w", d, err)
			}
		}
		return nil
	}
	for _, t := range tags {
		if err := walk(src.Tag(t)); err != nil {
			return nil, fmt.Errorf("tag %s: %w", t, err)
		}
	}
	return keep, nil
}

// look reads the manifest d: the digest it refers to (an attestation's
// subject, or none) and whether it is an index.
func look(src name.Repository, d string, opts []remote.Option) (string, bool, error) {
	desc, err := remote.Get(src.Digest(d), opts...)
	if err != nil {
		return "", false, err
	}
	var m struct {
		Subject *v1.Descriptor `json:"subject"`
	}
	if err := json.Unmarshal(desc.Manifest, &m); err != nil {
		return "", false, err
	}
	if m.Subject == nil {
		return "", desc.MediaType.IsIndex(), nil
	}
	return m.Subject.Digest.String(), desc.MediaType.IsIndex(), nil
}

func write(report string, out []pruned) error {
	b, _ := json.MarshalIndent(out, "", "  ")
	return os.WriteFile(report, b, 0o644)
}

// ghAPI is the versions of one package in GitHub's REST API.
type ghAPI struct {
	base, token string
}

// list pages through the versions until a page is empty.
func (g ghAPI) list() ([]version, error) {
	var all []version
	for page := 1; page <= 500; page++ {
		resp, err := g.do(http.MethodGet, g.base+"?per_page=100&page="+strconv.Itoa(page))
		if err != nil {
			return nil, err
		}
		var vs []version
		err = json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&vs)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("versions, page %d: %w", page, err)
		}
		if len(vs) == 0 {
			return all, nil
		}
		all = append(all, vs...)
	}
	return nil, errors.New("versions: more than 500 pages")
}

func (g ghAPI) remove(id int64) error {
	resp, err := g.do(http.MethodDelete, g.base+"/"+strconv.FormatInt(id, 10))
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// do makes the request, waits as long as a rate limit asks and tries
// again (five times at most), and turns any other answer than a success
// into an error.
func (g ghAPI) do(method, u string) (*http.Response, error) {
	for try := 0; ; try++ {
		req, err := http.NewRequest(method, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("Authorization", "Bearer "+g.token)
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode < 300 {
			return resp, nil
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		wait := retryAfter(resp)
		if wait == 0 || try == 5 {
			return nil, fmt.Errorf("%s %s: %s: %s", method, u, resp.Status, body)
		}
		log.Printf("%s %s: %s, again in %s", method, u, resp.Status, wait)
		time.Sleep(wait)
	}
}

// retryAfter is how long a rate limit's answer (429, or 403 with
// Retry-After or no requests left) asks to wait; 0 for any other answer.
func retryAfter(resp *http.Response) time.Duration {
	if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusForbidden {
		return 0
	}
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
		return time.Duration(s) * time.Second
	}
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		if r, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			if d := time.Until(time.Unix(r, 0)); d > 0 {
				return d + time.Second
			}
		}
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return time.Minute
	}
	return 0
}
