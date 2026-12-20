package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/types"
)

// A tagged index with its image and attestation, an old index with its
// image that no tag names any more, an attestation of the tagged image
// (by its subject), and a new image that nothing names yet: only the old
// index and its image go, the index first, and a listing deletes nothing.
func TestPruneDeletesWhatNoTagUses(t *testing.T) {
	pace = 0
	srv := httptest.NewServer(registry.New())
	t.Cleanup(srv.Close)
	repo := strings.TrimPrefix(srv.URL, "http://") + "/cairophp/cairo-builder"
	r, _ := name.NewRepository(repo)

	image := func(file string) v1.Image {
		img, err := mutate.AppendLayers(empty.Image, layerOf(t, map[string]string{file: file}))
		if err != nil {
			t.Fatal(err)
		}
		return mutate.ConfigMediaType(mutate.MediaType(img, types.OCIManifestSchema1), types.OCIConfigJSON)
	}
	index := func(imgs ...v1.Image) v1.ImageIndex {
		idx := mutate.IndexMediaType(empty.Index, types.OCIImageIndex)
		for i, img := range imgs {
			p := &v1.Platform{OS: "linux", Architecture: "amd64"}
			if i > 0 {
				p = &v1.Platform{OS: "unknown", Architecture: "unknown"}
			}
			idx = mutate.AppendManifests(idx, mutate.IndexAddendum{Add: img, Descriptor: v1.Descriptor{Platform: p}})
		}
		return idx
	}
	digest := func(d interface{ Digest() (v1.Hash, error) }) string {
		h, err := d.Digest()
		if err != nil {
			t.Fatal(err)
		}
		return h.String()
	}

	cur, att := image("new"), image("attestation")
	tagged := index(cur, att)
	old := image("old")
	oldIdx := index(old)
	ref := mutate.Subject(image("provenance"), v1.Descriptor{MediaType: types.OCIManifestSchema1, Digest: mustHash(t, cur), Size: 1}).(v1.Image)
	fresh := image("fresh")
	if err := remote.WriteIndex(r.Tag("1.0"), tagged); err != nil {
		t.Fatal(err)
	}
	if err := remote.WriteIndex(r.Digest(digest(oldIdx)), oldIdx); err != nil {
		t.Fatal(err)
	}
	for _, img := range []v1.Image{ref, fresh} {
		if err := remote.Write(r.Digest(digest(img)), img); err != nil {
			t.Fatal(err)
		}
	}

	long := time.Now().Add(-48 * time.Hour)
	all := []version{
		ver(1, digest(tagged), long, "1.0"), ver(2, digest(cur), long), ver(3, digest(att), long),
		ver(4, digest(old), long), ver(5, digest(oldIdx), long), ver(6, digest(ref), long),
		ver(7, digest(fresh), time.Now()),
	}
	var mu sync.Mutex
	var deleted []int64
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		const path = "/orgs/cairophp/packages/container/cairo-builder/versions"
		if req.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no token", http.StatusUnauthorized)
			return
		}
		switch {
		case req.Method == http.MethodGet && req.URL.Path == path:
			page, _ := strconv.Atoi(req.URL.Query().Get("page"))
			lo, hi := min((page-1)*3, len(all)), min(page*3, len(all)) // pages of 3
			json.NewEncoder(w).Encode(all[lo:hi])
		case req.Method == http.MethodDelete && strings.HasPrefix(req.URL.Path, path+"/"):
			id, _ := strconv.ParseInt(strings.TrimPrefix(req.URL.Path, path+"/"), 10, 64)
			mu.Lock()
			deleted = append(deleted, id)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(api.Close)
	t.Setenv("REGISTRY_TOKEN", "tok")

	report := filepath.Join(t.TempDir(), "prune.json")
	if err := prune(repo, api.URL, false, report); err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 0 {
		t.Fatalf("a listing deleted %v", deleted)
	}
	if err := prune(repo, api.URL, true, report); err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 2 || deleted[0] != 5 || deleted[1] != 4 {
		t.Fatalf("deleted %v: want the old index (5), then its image (4)", deleted)
	}
	var out []pruned
	b, _ := os.ReadFile(report)
	json.Unmarshal(b, &out)
	actions := map[int64]string{}
	for _, p := range out {
		actions[p.ID] = p.Action
	}
	if actions[7] != "kept: less than a day old" || actions[4] != "deleted" || actions[6] == "deleted" {
		t.Errorf("report %v", actions)
	}

	// The registry tags the attestation itself (the referrers tag of its
	// subject), which keeps it; without that tag, its subject does.
	keep := map[string]bool{digest(tagged): true, digest(cur): true, digest(att): true}
	kept, gone := sortOut(r, all, keep, nil)
	if len(gone) != 2 || len(kept) != 2 || kept[0].ID != 6 || !strings.HasPrefix(kept[0].Action, "kept: refers to "+digest(cur)) {
		t.Errorf("kept %+v, gone %d", kept, len(gone))
	}
}

func ver(id int64, digest string, created time.Time, tags ...string) version {
	v := version{ID: id, Name: digest, CreatedAt: created}
	v.Metadata.Container.Tags = tags
	return v
}

func mustHash(t *testing.T, img v1.Image) v1.Hash {
	h, err := img.Digest()
	if err != nil {
		t.Fatal(err)
	}
	return h
}
