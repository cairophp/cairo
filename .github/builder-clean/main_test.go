package main

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/google/go-containerregistry/pkg/v1/types"
)

func layerOf(t *testing.T, files map[string]string) v1.Layer {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		io.WriteString(tw, body)
	}
	tw.Close()
	l, err := tarball.LayerFromReader(bytes.NewReader(b.Bytes()), tarball.WithMediaType(types.OCILayer))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// The tags of an image with the checkout's .git in a layer, as a builder
// was published: an index per architecture with an attestation, and an
// alias of it. The cleaner gives both an image without src/.git, keeps the
// other layer and the config's settings, and a second run finds nothing.
func TestCleanerTakesOutTheCheckoutsGit(t *testing.T) {
	srv := httptest.NewServer(registry.New())
	t.Cleanup(srv.Close)
	repo := strings.TrimPrefix(srv.URL, "http://") + "/cairo-builder"
	base := layerOf(t, map[string]string{"usr/bin/tool": "binary"})
	src := layerOf(t, map[string]string{
		"src/go.mod":        "module x",
		"src/.git/config":   "[http \"https://github.com/\"]\n\textraheader = AUTHORIZATION: basic eA==\n",
		"src/.git/HEAD":     "ref: refs/heads/main\n",
		"src/scripts/build": "#!/bin/sh\n",
	})
	img, err := mutate.AppendLayers(empty.Image, base, src)
	if err != nil {
		t.Fatal(err)
	}
	img = mutate.MediaType(img, types.OCIManifestSchema1)
	img = mutate.ConfigMediaType(img, types.OCIConfigJSON)
	cfg, _ := img.ConfigFile()
	cfg.Config.Entrypoint = []string{"/src/scripts/build"}
	cfg.Config.Env = []string{"CAIRO_VERSION=v9.9.9"}
	img, _ = mutate.ConfigFile(img, cfg)
	att := mutate.MediaType(empty.Image, types.OCIManifestSchema1)
	idx := mutate.AppendManifests(mutate.IndexMediaType(empty.Index, types.OCIImageIndex),
		mutate.IndexAddendum{Add: img, Descriptor: v1.Descriptor{Platform: &v1.Platform{OS: "linux", Architecture: "amd64"}}},
		mutate.IndexAddendum{Add: att, Descriptor: v1.Descriptor{Platform: &v1.Platform{OS: "unknown", Architecture: "unknown"}}})
	r, _ := name.NewRepository(repo)
	for _, tag := range []string{"9.9.9-php8.6-amd64", "9.9-php8.6", "1.0.0"} {
		if err := remote.WriteIndex(r.Tag(tag), idx); err != nil {
			t.Fatal(err)
		}
	}
	oldDigest, _ := idx.Digest()

	report := filepath.Join(t.TempDir(), "r.json")
	if err := run(repo, `^9\.`, "", true, report); err != nil {
		t.Fatal(err)
	}
	var results []result
	b, _ := os.ReadFile(report)
	json.Unmarshal(b, &results)
	if len(results) != 2 || results[0].New == "" || results[0].New != results[1].New || results[0].Old != oldDigest.String() {
		t.Fatalf("results %+v", results)
	}
	got, err := remote.Index(r.Tag("9.9.9-php8.6-amd64"))
	if err != nil {
		t.Fatal(err)
	}
	im, _ := got.IndexManifest()
	if len(im.Manifests) != 1 || im.Manifests[0].Platform.Architecture != "amd64" {
		t.Fatalf("index %+v: want the image alone, no attestation", im.Manifests)
	}
	clean, _ := got.Image(im.Manifests[0].Digest)
	layers, _ := clean.Layers()
	if len(layers) != 2 {
		t.Fatalf("%d layers", len(layers))
	}
	if d0, _ := layers[0].Digest(); d0 != mustDigest(t, base) {
		t.Error("the layer without .git was written again")
	}
	rc, _ := layers[1].Uncompressed()
	tr := tar.NewReader(rc)
	var names []string
	for h, err := tr.Next(); err == nil; h, err = tr.Next() {
		names = append(names, h.Name)
	}
	if strings.Contains(strings.Join(names, " "), ".git") || len(names) != 2 {
		t.Errorf("the cleaned layer holds %v", names)
	}
	cf, _ := clean.ConfigFile()
	if cf.Config.Entrypoint[0] != "/src/scripts/build" || cf.Config.Env[0] != "CAIRO_VERSION=v9.9.9" {
		t.Errorf("config %+v: want the settings kept", cf.Config)
	}
	if diff, _ := layers[1].DiffID(); cf.RootFS.DiffIDs[1] != diff {
		t.Error("the config's diff_id is not the new layer's")
	}
	if _, err := remote.Index(r.Digest(oldDigest.String())); err != nil {
		t.Errorf("the old index is gone: %v", err)
	}
	if one, _ := remote.Head(r.Tag("1.0.0")); one.Digest != oldDigest {
		t.Error("a tag that does not match was changed")
	}

	if err := run(repo, `^9\.`, "", true, report); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(report)
	results = nil
	json.Unmarshal(b, &results)
	for _, r := range results {
		if r.New != "" || r.Why != "clean already" {
			t.Errorf("a second run: %+v", r)
		}
	}
}

func mustDigest(t *testing.T, l v1.Layer) v1.Hash {
	d, err := l.Digest()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// A read of a layer that breaks off in the middle, as one of a large layer
// from ghcr.io did, is read again: the tags on the layer are cleaned, not
// left as they were.
func TestALayerReadThatBreaksOffIsReadAgain(t *testing.T) {
	src := layerOf(t, map[string]string{
		"src/.git/config": "[core]\n",
		"src/go.mod":      strings.Repeat("module x\n", 4096),
	})
	path := "/blobs/" + mustDigest(t, src).String()
	broken := false
	reg := registry.New()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, path) || broken {
			reg.ServeHTTP(w, r)
			return
		}
		broken = true
		size, _ := src.Size()
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		rc, _ := src.Compressed()
		defer rc.Close()
		io.CopyN(w, rc, size/2) // and no more: the client reads an unexpected EOF
	}))
	t.Cleanup(srv.Close)
	repo := strings.TrimPrefix(srv.URL, "http://") + "/cairo-builder"
	img, err := mutate.AppendLayers(empty.Image, src)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := name.NewRepository(repo)
	if err := remote.Write(r.Tag("9.9.9"), img); err != nil {
		t.Fatal(err)
	}

	report := filepath.Join(t.TempDir(), "r.json")
	if err := run(repo, `^9\.`, "", true, report); err != nil {
		t.Fatal(err)
	}
	var results []result
	b, _ := os.ReadFile(report)
	json.Unmarshal(b, &results)
	if !broken || len(results) != 1 || results[0].New == "" || results[0].Why != "" {
		t.Fatalf("broken %v, results %+v: want the tag cleaned", broken, results)
	}
}
