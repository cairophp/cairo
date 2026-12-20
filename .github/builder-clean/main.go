// Command builder-clean takes the checkout's .git directory out of the
// published builder images (ghcr.io/cairophp/cairo-builder), which their
// `COPY . .` layer carried before .dockerignore left it out, and points
// every tag at the cleaned image.
//
// Only a layer that holds src/.git changes: it is written again without
// it, with the media type it had, and every other layer blob is the same
// one. The image's config changes only in the diff_ids of such layers, by
// a replacement in its bytes, so everything else in it (env, entrypoint,
// history) stays as it was. Every layer of every image is read once (by
// digest) to see that no other one holds a .git directory; an image where
// one does is left alone and reported. An index gets the new digests of
// its images and loses its attestations, which describe the old ones.
//
// Cleaning deletes nothing: the old manifests stay in the registry,
// untagged. Run it again and it finds nothing left to clean. -prune then
// deletes the versions of the package that no tag uses (prune.go).
//
//	builder-clean -repo ghcr.io/cairophp/cairo-builder -match '^0\.1[4-8]($|[-.])' [-push]
//	builder-clean -repo ... -match '^0\.18\.0-php8\.6-amd64$' -to localhost:5000/cairo-builder
//	builder-clean -repo ghcr.io/cairophp/cairo-builder -prune [-push]
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/static"
	"github.com/google/go-containerregistry/pkg/v1/types"
)

func main() {
	repo := flag.String("repo", "ghcr.io/cairophp/cairo-builder", "the repository of the images")
	match := flag.String("match", `^0\.1[4-8]($|[-.])`, "the tags to clean (a regular expression)")
	to := flag.String("to", "", "write the cleaned images to this repository instead (a dry run against a local registry)")
	push := flag.Bool("push", false, "write over the tags of -repo (with -prune: delete)")
	report := flag.String("report", "builder-clean.json", "where the old and new digests are written")
	pruneOld := flag.Bool("prune", false, "instead of cleaning, list the versions of the package that no tag uses (delete them with -push)")
	api := flag.String("api", "https://api.github.com", "GitHub's API, for -prune")
	flag.Parse()
	var err error
	if *pruneOld {
		err = prune(*repo, *api, *push, *report)
	} else {
		err = run(*repo, *match, *to, *push, *report)
	}
	if err != nil {
		log.Fatal(err)
	}
}

// result is what became of one tag.
type result struct {
	Tag string `json:"tag"`
	Old string `json:"old"`
	New string `json:"new,omitempty"` // empty: nothing to clean
	Why string `json:"why,omitempty"` // why it was left alone
}

type cleaner struct {
	src, dst name.Repository
	write    bool
	opts     []remote.Option // for src
	dstOpts  []remote.Option

	mu       sync.Mutex
	layers   map[v1.Hash]*layerFix // by the digest of the old layer
	images   map[v1.Hash]*fixed    // by the digest of the old manifest
	uploaded map[v1.Hash]bool
}

// layerFix is what a layer needs: nothing, a new blob, or it cannot be
// cleaned here.
type layerFix struct {
	once    sync.Once
	err     error
	stray   string // a .git directory outside src/
	newBlob []byte // the layer without src/.git, compressed as it was
	digest  v1.Hash
	diffOld v1.Hash
	diffNew v1.Hash
}

// fixed is a manifest written again: its bytes, its digest, or why not.
type fixed struct {
	raw    []byte
	mt     types.MediaType
	digest v1.Hash
	same   bool
	why    string
}

func run(repo, match, to string, push bool, report string) error {
	if to == "" && !push {
		return errors.New("say where to: -push (over the tags) or -to a repository")
	}
	re, err := regexp.Compile(match)
	if err != nil {
		return err
	}
	src, err := name.NewRepository(repo)
	if err != nil {
		return err
	}
	c := &cleaner{src: src, dst: src, write: true, layers: map[v1.Hash]*layerFix{}, images: map[v1.Hash]*fixed{}, uploaded: map[v1.Hash]bool{}}
	c.opts = []remote.Option{remote.WithAuth(auth())}
	c.dstOpts = c.opts
	if to != "" {
		if c.dst, err = name.NewRepository(to, name.Insecure); err != nil {
			return err
		}
		c.dstOpts = []remote.Option{remote.WithAuth(authn.Anonymous)}
	}
	tags, err := remote.List(src, c.opts...)
	if err != nil {
		return err
	}
	sort.Strings(tags)
	c.prescan(tags, re)
	var results []result
	for _, tag := range tags {
		if !re.MatchString(tag) {
			continue
		}
		r := c.tag(tag)
		log.Printf("%s: %s -> %s %s", r.Tag, short(r.Old), short(r.New), r.Why)
		results = append(results, r)
	}
	b, _ := json.MarshalIndent(results, "", "  ")
	return os.WriteFile(report, b, 0o644)
}

// auth is the token of the job (GITHUB_TOKEN) for ghcr.io, or nobody.
func auth() authn.Authenticator {
	if t := os.Getenv("REGISTRY_TOKEN"); t != "" {
		return &authn.Basic{Username: cmpOr(os.Getenv("REGISTRY_USER"), "x"), Password: t}
	}
	return authn.Anonymous
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func short(h string) string {
	if len(h) > 19 {
		return h[:19]
	}
	return h
}

func (c *cleaner) tag(tag string) result {
	ref := c.src.Tag(tag)
	desc, err := remote.Get(ref, c.opts...)
	if err != nil {
		return result{Tag: tag, Why: err.Error()}
	}
	r := result{Tag: tag, Old: desc.Digest.String()}
	f := c.manifest(desc.Digest, desc.MediaType, desc.Manifest)
	switch {
	case f.why != "":
		r.Why = f.why
	case f.same:
		r.Why = "clean already"
	default:
		if err := c.put(c.dst.Tag(tag), f); err != nil {
			r.Why = err.Error()
			return r
		}
		r.New = f.digest.String()
	}
	return r
}

// manifest is the cleaned form of the manifest with digest d, made once.
func (c *cleaner) manifest(d v1.Hash, mt types.MediaType, raw []byte) *fixed {
	c.mu.Lock()
	if f, ok := c.images[d]; ok {
		c.mu.Unlock()
		return f
	}
	c.mu.Unlock()
	var f *fixed
	if mt.IsIndex() {
		f = c.index(raw, mt)
	} else {
		f = c.image(raw, mt)
	}
	c.mu.Lock()
	c.images[d] = f
	c.mu.Unlock()
	return f
}

func (c *cleaner) index(raw []byte, mt types.MediaType) *fixed {
	var idx v1.IndexManifest
	if err := json.Unmarshal(raw, &idx); err != nil {
		return &fixed{why: err.Error()}
	}
	same := true
	kept := idx.Manifests[:0]
	for _, m := range idx.Manifests {
		if m.Platform != nil && m.Platform.OS == "unknown" {
			same = false // an attestation of the old image: left out
			continue
		}
		child, err := remote.Get(c.src.Digest(m.Digest.String()), c.opts...)
		if err != nil {
			return &fixed{why: err.Error()}
		}
		f := c.manifest(m.Digest, m.MediaType, child.Manifest)
		if f.why != "" {
			return &fixed{why: m.Digest.String() + ": " + f.why}
		}
		if !f.same {
			if err := c.put(c.dst.Digest(f.digest.String()), f); err != nil {
				return &fixed{why: err.Error()}
			}
			m.Digest, m.Size, same = f.digest, int64(len(f.raw)), false
		}
		kept = append(kept, m)
	}
	if same {
		return &fixed{same: true}
	}
	idx.Manifests = kept
	return sealed(&idx, mt)
}

func (c *cleaner) image(raw []byte, mt types.MediaType) *fixed {
	var m v1.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return &fixed{why: err.Error()}
	}
	config, err := c.blob(m.Config.Digest)
	if err != nil {
		return &fixed{why: err.Error()}
	}
	same := true
	for i, l := range m.Layers {
		fix := c.layer(l)
		switch {
		case fix.err != nil:
			return &fixed{why: fmt.Sprintf("layer %s: %v", l.Digest, fix.err)}
		case fix.stray != "":
			return &fixed{why: fmt.Sprintf("layer %s holds %s: left for a rebuild", l.Digest, fix.stray)}
		case fix.newBlob == nil:
			continue
		}
		old, repl := []byte(`"`+fix.diffOld.String()+`"`), []byte(`"`+fix.diffNew.String()+`"`)
		if bytes.Count(config, old) != 1 {
			return &fixed{why: fmt.Sprintf("layer %s: its diff_id is not in the config once", l.Digest)}
		}
		config = bytes.Replace(config, old, repl, 1)
		if err := c.upload(fix.digest, fix.newBlob, l.MediaType); err != nil {
			return &fixed{why: err.Error()}
		}
		m.Layers[i].Digest, m.Layers[i].Size, same = fix.digest, int64(len(fix.newBlob)), false
	}
	if same {
		return &fixed{same: true}
	}
	cfg := static.NewLayer(config, m.Config.MediaType)
	d, _ := cfg.Digest()
	if err := c.upload(d, config, m.Config.MediaType); err != nil {
		return &fixed{why: err.Error()}
	}
	m.Config.Digest, m.Config.Size = d, int64(len(config))
	return sealed(&m, mt)
}

func sealed(v any, mt types.MediaType) *fixed {
	raw, err := json.Marshal(v)
	if err != nil {
		return &fixed{why: err.Error()}
	}
	d, _, _ := v1.SHA256(bytes.NewReader(raw))
	return &fixed{raw: raw, mt: mt, digest: d}
}

func (c *cleaner) blob(d v1.Hash) ([]byte, error) {
	l, err := remote.Layer(c.src.Digest(d.String()), c.opts...)
	if err != nil {
		return nil, err
	}
	r, err := l.Compressed()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

// layer reads the layer once: whether it holds a .git directory, and
// without src/.git when it does.
func (c *cleaner) layer(l v1.Descriptor) *layerFix {
	c.mu.Lock()
	fix, ok := c.layers[l.Digest]
	if !ok {
		fix = &layerFix{}
		c.layers[l.Digest] = fix
	}
	c.mu.Unlock()
	// A read of a large layer can break off (unexpected EOF, seen on
	// ghcr.io), and the tags on it would be left as they were: read again.
	fix.once.Do(func() {
		for try := 1; ; try++ {
			fix.stray, fix.newBlob = "", nil
			if fix.err = c.scan(l, fix); fix.err == nil || try == 3 {
				return
			}
			log.Printf("layer %s, read %d: %v", l.Digest, try, fix.err)
			time.Sleep(time.Duration(try) * time.Second)
		}
	})
	return fix
}

func (c *cleaner) scan(l v1.Descriptor, fix *layerFix) error {
	if l.MediaType != types.DockerLayer && l.MediaType != types.OCILayer {
		return fmt.Errorf("a layer of type %s", l.MediaType)
	}
	layer, err := remote.Layer(c.src.Digest(l.Digest.String()), c.opts...)
	if err != nil {
		return err
	}
	// A first read only looks: most layers are large and hold no .git.
	found := false
	err = entries(layer, func(p string, tr *tar.Reader) error {
		if inSrcGit(p) {
			found = true
		} else if strings.Contains("/"+p+"/", "/.git/") && gitConfigWithHeader(p, tr) {
			fix.stray = p
		}
		return nil
	})
	if err != nil || !found || fix.stray != "" {
		return err
	}
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	tw := tar.NewWriter(zw)
	err = entries(layer, func(p string, tr *tar.Reader) error {
		return nil
	}, tw)
	if err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	fix.newBlob = out.Bytes()
	fix.digest, _, _ = v1.SHA256(bytes.NewReader(fix.newBlob))
	if fix.diffOld, err = layer.DiffID(); err != nil {
		return err
	}
	zr, err := gzip.NewReader(bytes.NewReader(fix.newBlob))
	if err != nil {
		return err
	}
	fix.diffNew, _, err = v1.SHA256(zr)
	return err
}

func inSrcGit(p string) bool {
	return p == "src/.git" || strings.HasPrefix(p, "src/.git/") || p == "src/.wh..git"
}

// entries calls each for every entry of the layer, and copies to w (when
// there is one) each entry that is not under src/.git.
func entries(layer v1.Layer, each func(string, *tar.Reader) error, w ...*tar.Writer) error {
	rc, err := layer.Uncompressed()
	if err != nil {
		return err
	}
	defer rc.Close()
	tr := tar.NewReader(rc)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		p := strings.TrimPrefix(h.Name, "./")
		if len(w) == 0 {
			if err := each(p, tr); err != nil {
				return err
			}
			continue
		}
		if inSrcGit(p) {
			continue
		}
		if err := w[0].WriteHeader(h); err != nil {
			return err
		}
		if _, err := io.Copy(w[0], tr); err != nil {
			return err
		}
	}
}

// gitConfigWithHeader says whether the entry at p, which tr is at, is the
// config of a git directory that holds an extraheader (a credential). It
// reads the entry only when it is such a config.
func gitConfigWithHeader(p string, tr *tar.Reader) bool {
	if !strings.HasSuffix(p, ".git/config") {
		return false
	}
	b, _ := io.ReadAll(io.LimitReader(tr, 1<<20))
	return bytes.Contains(bytes.ToLower(b), []byte("extraheader"))
}

func (c *cleaner) upload(d v1.Hash, b []byte, mt types.MediaType) error {
	c.mu.Lock()
	done := c.uploaded[d]
	c.mu.Unlock()
	if done {
		return nil
	}
	if err := remote.WriteLayer(c.dst, static.NewLayer(b, mt), c.dstOpts...); err != nil {
		return err
	}
	c.mu.Lock()
	c.uploaded[d] = true
	c.mu.Unlock()
	return nil
}

// put writes a manifest under ref. Its layers must be in the destination:
// for another repository than the source, the unchanged ones are copied
// first (a dry run's).
func (c *cleaner) put(ref name.Reference, f *fixed) error {
	if c.dst.String() != c.src.String() && !f.mt.IsIndex() {
		if err := c.copyBlobs(f); err != nil {
			return err
		}
	}
	return remote.Put(ref, rawManifest{f.raw, f.mt}, c.dstOpts...)
}

func (c *cleaner) copyBlobs(f *fixed) error {
	var m v1.Manifest
	if err := json.Unmarshal(f.raw, &m); err != nil {
		return err
	}
	for _, l := range m.Layers {
		c.mu.Lock()
		done := c.uploaded[l.Digest]
		c.mu.Unlock()
		if done {
			continue
		}
		layer, err := remote.Layer(c.src.Digest(l.Digest.String()), c.opts...)
		if err != nil {
			return err
		}
		if err := remote.WriteLayer(c.dst, layer, c.dstOpts...); err != nil {
			return err
		}
		c.mu.Lock()
		c.uploaded[l.Digest] = true
		c.mu.Unlock()
	}
	return nil
}

type rawManifest struct {
	raw []byte
	mt  types.MediaType
}

func (r rawManifest) RawManifest() ([]byte, error)        { return r.raw, nil }
func (r rawManifest) MediaType() (types.MediaType, error) { return r.mt, nil }

// prescan reads every layer of the tags' images, eight at a time, so that
// the tags are then written from what is known.
func (c *cleaner) prescan(tags []string, re *regexp.Regexp) {
	seen := map[v1.Hash]bool{}
	var layers []v1.Descriptor
	var images func(d v1.Hash) error
	images = func(d v1.Hash) error {
		if seen[d] {
			return nil
		}
		seen[d] = true
		desc, err := remote.Get(c.src.Digest(d.String()), c.opts...)
		if err != nil {
			return err
		}
		if desc.MediaType.IsIndex() {
			var idx v1.IndexManifest
			if err := json.Unmarshal(desc.Manifest, &idx); err != nil {
				return err
			}
			for _, m := range idx.Manifests {
				if m.Platform == nil || m.Platform.OS != "unknown" {
					if err := images(m.Digest); err != nil {
						return err
					}
				}
			}
			return nil
		}
		var m v1.Manifest
		if err := json.Unmarshal(desc.Manifest, &m); err != nil {
			return err
		}
		for _, l := range m.Layers {
			if !seen[l.Digest] {
				seen[l.Digest] = true
				layers = append(layers, l)
			}
		}
		return nil
	}
	for _, tag := range tags {
		if !re.MatchString(tag) {
			continue
		}
		desc, err := remote.Head(c.src.Tag(tag), c.opts...)
		if err == nil {
			err = images(desc.Digest)
		}
		if err != nil {
			log.Printf("%s: %v", tag, err)
		}
	}
	log.Printf("%d layers to read", len(layers))
	work := make(chan v1.Descriptor)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for l := range work {
				if fix := c.layer(l); fix.err != nil || fix.stray != "" || fix.newBlob != nil {
					log.Printf("layer %s: err %v, stray %q, cleaned %v", l.Digest, fix.err, fix.stray, fix.newBlob != nil)
				}
			}
		}()
	}
	for _, l := range layers {
		work <- l
	}
	close(work)
	wg.Wait()
}
