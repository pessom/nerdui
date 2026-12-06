// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/containerd/errdefs"
)

// fakeRegistry is a distribution API with bearer tokens: one repository "app" whose tag
// "multi" is a two-platform index and "v1" a single image.
type fakeRegistry struct {
	mu        sync.Mutex
	manifests map[string][]byte // tag or digest → manifest
	types     map[string]string
	deleted   []string
	allowDel  bool
}

const (
	cfgDigest = "sha256:c0f19"
	imgAmd64  = `{"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"digest":"sha256:c0f19","size":10},"layers":[{"size":1000},{"size":24}]}`
)

func newFakeRegistry(t *testing.T) (*httptest.Server, *fakeRegistry) {
	t.Helper()
	f := &fakeRegistry{manifests: map[string][]byte{}, types: map[string]string{}, allowDel: true}
	index := `{"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[` +
		`{"digest":"sha256:amd","size":300,"platform":{"os":"linux","architecture":"amd64"}},` +
		`{"digest":"sha256:att","size":300,"platform":{"os":"unknown","architecture":"unknown"}}]}`
	f.put("multi", []byte(index), "application/vnd.oci.image.index.v1+json")
	f.put("sha256:amd", []byte(imgAmd64), "application/vnd.oci.image.manifest.v1+json")
	f.put("v1", []byte(imgAmd64), "application/vnd.oci.image.manifest.v1+json")
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "t0k"})
			return
		}
		if r.Header.Get("Authorization") != "Bearer t0k" {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s/token",service="fake",scope="repository:app:pull"`, srv.URL))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.serve(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, f
}

func (f *fakeRegistry) put(ref string, b []byte, mt string) {
	f.manifests[ref], f.types[ref] = b, mt
}

func (f *fakeRegistry) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := strings.TrimPrefix(r.URL.Path, "/v2")
	switch {
	case p == "/_catalog":
		_ = json.NewEncoder(w).Encode(map[string][]string{"repositories": {"app", "team/api", "other"}})
	case p == "/app/tags/list":
		var tags []string
		for k := range f.manifests {
			if !strings.HasPrefix(k, "sha256:") {
				tags = append(tags, k)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"name": "app", "tags": tags})
	case p == "/app/blobs/"+cfgDigest:
		_, _ = io.WriteString(w, `{"created":"2027-01-02T03:04:05Z"}`)
	case strings.HasPrefix(p, "/app/manifests/"):
		ref := strings.TrimPrefix(p, "/app/manifests/")
		switch r.Method {
		case http.MethodGet:
			b, ok := f.manifests[ref]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"errors":[{"code":"MANIFEST_UNKNOWN","message":"manifest unknown"}]}`)
				return
			}
			w.Header().Set("Content-Type", f.types[ref])
			w.Header().Set("Docker-Content-Digest", "sha256:d-"+ref)
			_, _ = w.Write(b)
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			f.put(ref, b, r.Header.Get("Content-Type"))
			w.WriteHeader(http.StatusCreated)
		case http.MethodDelete:
			if !f.allowDel {
				w.WriteHeader(http.StatusMethodNotAllowed)
				_, _ = io.WriteString(w, `{"errors":[{"code":"UNSUPPORTED","message":"The operation is unsupported."}]}`)
				return
			}
			f.deleted = append(f.deleted, ref)
			w.WriteHeader(http.StatusAccepted)
		}
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestRegistryBrowser(t *testing.T) {
	srv, f := newFakeRegistry(t)
	reg := strings.TrimPrefix(srv.URL, "http://") // 127.0.0.1:port: plain HTTP, as nerdctl uses
	rb := registryBrowser{New("/nonexistent.sock", "default")}
	ctx := context.Background()

	repos, err := rb.Search(ctx, reg, "AP")
	if err != nil || len(repos) != 2 || repos[0].Name != "app" || repos[1].Name != "team/api" {
		t.Fatalf("search = %+v, %v", repos, err)
	}
	tags, err := rb.Tags(ctx, reg, "app")
	if err != nil || len(tags) != 2 || tags[0].Name != "multi" || tags[1].Name != "v1" {
		t.Fatalf("tags = %+v, %v", tags, err)
	}

	d, err := rb.Tag(ctx, reg, "app", "v1")
	if err != nil || d.Size != 1034 || d.Created == nil || d.Created.Year() != 2027 || d.Digest != "sha256:d-v1" {
		t.Fatalf("v1 = %+v, %v", d, err)
	}
	d, err = rb.Tag(ctx, reg, "app", "multi")
	if err != nil || len(d.Platforms) != 1 || d.Platforms[0].Architecture != "amd64" || d.Platforms[0].Size != 1034 || d.Created == nil {
		t.Fatalf("multi = %+v, %v", d, err)
	}
	if _, err := rb.Tag(ctx, reg, "app", "nope"); !errors.Is(err, errdefs.ErrNotFound) || !strings.Contains(err.Error(), "manifest unknown") {
		t.Fatalf("missing tag: %v", err)
	}

	if err := rb.Retag(ctx, reg, "app", "v1", "stable"); err != nil {
		t.Fatal(err)
	}
	if string(f.manifests["stable"]) != imgAmd64 || f.types["stable"] != "application/vnd.oci.image.manifest.v1+json" {
		t.Fatalf("retagged %q %q", f.manifests["stable"], f.types["stable"])
	}
	if dg, err := rb.DeleteTag(ctx, reg, "app", "stable"); err != nil || dg != "sha256:d-stable" || f.deleted[0] != "sha256:d-stable" {
		t.Fatalf("delete = %q, %v, %v", dg, err, f.deleted)
	}
	f.allowDel = false
	if _, err := rb.DeleteTag(ctx, reg, "app", "v1"); !errors.Is(err, errdefs.ErrFailedPrecondition) {
		t.Fatalf("delete refused: %v", err)
	}

	for _, bad := range []struct{ repo, tag string }{{"../x", "v1"}, {"App", "v1"}, {"app", "bad tag"}, {"app", ".x"}} {
		if _, err := rb.Tag(ctx, reg, bad.repo, bad.tag); !errors.Is(err, errdefs.ErrInvalidArgument) {
			t.Errorf("%q:%q: %v", bad.repo, bad.tag, err)
		}
	}
	if _, err := rb.Tags(ctx, "evil.example/x", "app"); !errors.Is(err, errdefs.ErrInvalidArgument) {
		t.Errorf("registry with a path: %v", err)
	}
}

// Docker Hub: search and tags from its own API, official images under library/.
func TestRegistryBrowserHub(t *testing.T) {
	var gotPath string
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.String()
		switch {
		case strings.HasPrefix(r.URL.Path, "/v2/search/repositories"):
			_, _ = io.WriteString(w, `{"results":[{"repo_name":"nginx","short_description":"web","star_count":5,"pull_count":9,"is_official":true}]}`)
		case r.URL.Path == "/v2/namespaces/library/repositories/nginx/tags":
			_, _ = io.WriteString(w, `{"results":[{"name":"1.27","digest":"sha256:a","full_size":123,"last_updated":"2027-02-03T00:00:00Z"}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer hub.Close()
	hubOverride = hub.URL
	defer func() { hubOverride = "" }()
	rb := registryBrowser{New("/nonexistent.sock", "default")}
	ctx := context.Background()

	repos, err := rb.Search(ctx, "", "nginx")
	if err != nil || len(repos) != 1 || !repos[0].Official || repos[0].Stars != 5 {
		t.Fatalf("search = %+v, %v", repos, err)
	}
	tags, err := rb.Tags(ctx, "docker.io", "nginx")
	if err != nil || len(tags) != 1 || tags[0].Size != 123 || tags[0].Updated == nil {
		t.Fatalf("tags = %+v, %v (%s)", tags, err, gotPath)
	}
	if _, err := rb.DeleteTag(ctx, "docker.io", "nginx", "1.27"); !errors.Is(err, errdefs.ErrNotImplemented) {
		t.Fatalf("hub delete: %v", err)
	}
	if _, err := rb.Search(ctx, "docker.io", " "); !errors.Is(err, errdefs.ErrInvalidArgument) {
		t.Fatalf("empty hub search: %v", err)
	}
}
