// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/containerd/containerd/v2/core/remotes/docker"
	dockerconfig "github.com/containerd/containerd/v2/core/remotes/docker/config"
	"github.com/containerd/errdefs"
	"github.com/containerd/nerdctl/v2/pkg/imgutil/dockerconfigresolver"
)

// Browsing registries (#50, #94, ADR-0066): search, tags, tag details, delete and retag,
// with the registry hosts nerdctl pulls from (credentials, hosts.d, TLS).

// DockerHub is the registry name of Docker Hub.
const DockerHub = "docker.io"

// RepoInfo is a repository found in a registry.
type RepoInfo struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Stars       int    `json:"stars,omitempty"`
	Pulls       int64  `json:"pulls,omitempty"`
	Official    bool   `json:"official,omitempty"`
}

// TagInfo is a tag of a repository; Docker Hub also gives its digest, size and date.
type TagInfo struct {
	Name    string     `json:"name"`
	Digest  string     `json:"digest,omitempty"`
	Size    int64      `json:"size,omitempty"`
	Updated *time.Time `json:"updated,omitempty"`
}

// Platform is one image of a multi-platform tag.
type Platform struct {
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
	Variant      string `json:"variant,omitempty"`
	Digest       string `json:"digest"`
	// Size is the compressed size of the image: its config and layers.
	Size int64 `json:"size,omitempty"`
}

// TagDetail describes what a tag points to.
type TagDetail struct {
	Name      string     `json:"name"`
	Digest    string     `json:"digest"`
	MediaType string     `json:"mediaType"`
	Size      int64      `json:"size,omitempty"`
	Created   *time.Time `json:"created,omitempty"`
	Platforms []Platform `json:"platforms,omitempty"`
}

// RegistryBrowser browses and changes the repositories of registries.
type RegistryBrowser interface {
	Search(ctx context.Context, registry, query string) ([]RepoInfo, error)
	Tags(ctx context.Context, registry, repo string) ([]TagInfo, error)
	Tag(ctx context.Context, registry, repo, tag string) (TagDetail, error)
	// DeleteTag deletes the manifest the tag points to, with every tag of the same digest.
	DeleteTag(ctx context.Context, registry, repo, tag string) (string, error)
	// Retag points newTag to the manifest of tag, in the same repository.
	Retag(ctx context.Context, registry, repo, tag, newTag string) error
}

// RegistryBrowser returns the registry browser of the host.
func (c *Client) RegistryBrowser() RegistryBrowser { return registryBrowser{c} }

type registryBrowser struct{ c *Client }

const (
	maxSearchResults = 100
	maxTags          = 1000
	maxPlatforms     = 12
	maxManifestBytes = 4 << 20
	hubAPI           = "https://hub.docker.com"
	registryTimeout  = 30 * time.Second
)

// manifestAccept are the manifest media types nerdui reads.
var manifestAccept = strings.Join([]string{
	"application/vnd.oci.image.index.v1+json",
	"application/vnd.docker.distribution.manifest.list.v2+json",
	"application/vnd.oci.image.manifest.v1+json",
	"application/vnd.docker.distribution.manifest.v2+json",
}, ", ")

var (
	repoNameRe = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*$`)
	tagRe      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
)

// hubOverride replaces hub.docker.com in tests.
var hubOverride string

func hubBase() string {
	if hubOverride != "" {
		return hubOverride
	}
	return hubAPI
}

// normRegistry returns the registry's canonical name: docker.io for Docker Hub.
func normRegistry(registry string) (string, error) {
	r := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(registry), "https://"), "http://"), "/")
	switch r {
	case "", "docker.io", "index.docker.io", "registry-1.docker.io", "index.docker.io/v1":
		return DockerHub, nil
	}
	if strings.ContainsAny(r, "/?#@ ") {
		return "", fmt.Errorf("%w: invalid registry %q", errdefs.ErrInvalidArgument, registry)
	}
	if _, err := dockerconfigresolver.Parse(r); err != nil {
		return "", fmt.Errorf("%w: invalid registry %q", errdefs.ErrInvalidArgument, registry)
	}
	return r, nil
}

// normRepo checks a repository name; Docker Hub's official images live under library/.
func normRepo(registry, repo string) (string, error) {
	repo = strings.Trim(strings.TrimSpace(repo), "/")
	if !repoNameRe.MatchString(repo) || len(repo) > 255 {
		return "", fmt.Errorf("%w: invalid repository %q", errdefs.ErrInvalidArgument, repo)
	}
	if registry == DockerHub && !strings.Contains(repo, "/") {
		repo = "library/" + repo
	}
	return repo, nil
}

func checkTag(tag string) error {
	if !tagRe.MatchString(tag) {
		return fmt.Errorf("%w: invalid tag %q", errdefs.ErrInvalidArgument, tag)
	}
	return nil
}

// host returns the registry's own host (not a mirror), as nerdctl configures it.
func (rb registryBrowser) host(ctx context.Context, registry string) (docker.RegistryHost, error) {
	cfg := rb.c.nerdctlFor(rb.c.namespace)
	opts := []dockerconfigresolver.Opt{dockerconfigresolver.WithHostsDirs(cfg.HostsDir)}
	if cfg.InsecureRegistry {
		opts = append(opts, dockerconfigresolver.WithSkipVerifyCerts(true))
	}
	ho, err := dockerconfigresolver.NewHostOptions(ctx, registry, opts...)
	if err != nil {
		return docker.RegistryHost{}, fmt.Errorf("registry %s: %w", registry, err)
	}
	hosts, err := dockerconfig.ConfigureHosts(ctx, *ho)(registry)
	if err != nil || len(hosts) == 0 {
		return docker.RegistryHost{}, fmt.Errorf("registry %s: no host configured: %w", registry, err)
	}
	// Mirrors come first; the registry itself is the last host.
	return hosts[len(hosts)-1], nil
}

// registryError turns an unexpected response into an error with the registry's message.
func registryError(resp *http.Response, what string) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var e struct {
		Errors []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	msg := strings.TrimSpace(string(body))
	if json.Unmarshal(body, &e) == nil && len(e.Errors) > 0 {
		msg = e.Errors[0].Message
		if msg == "" {
			msg = e.Errors[0].Code
		}
	}
	if len(msg) > 300 {
		msg = msg[:300]
	}
	detail := fmt.Sprintf("%s: the registry answered %s", what, resp.Status)
	if msg != "" {
		detail += ": " + msg
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%w: %s (log in to the registry on the Registries page)", errdefs.ErrPermissionDenied, detail)
	case http.StatusNotFound:
		return fmt.Errorf("%w: %s", errdefs.ErrNotFound, detail)
	case http.StatusMethodNotAllowed:
		return fmt.Errorf("%w: %s (the registry does not allow it)", errdefs.ErrFailedPrecondition, detail)
	}
	return errors.New(detail)
}

// do sends a request to the registry's /v2 API, answering its authentication challenge once.
func (rb registryBrowser) do(ctx context.Context, h docker.RegistryHost, method, path string, header http.Header, body []byte) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, registryTimeout)
	send := func() (*http.Response, error) {
		var r io.Reader
		if body != nil {
			r = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, h.Scheme+"://"+h.Host+h.Path+path, r)
		if err != nil {
			return nil, err
		}
		for k, v := range h.Header {
			req.Header[k] = v
		}
		for k, v := range header {
			req.Header[k] = v
		}
		if h.Authorizer != nil {
			if err := h.Authorizer.Authorize(ctx, req); err != nil {
				return nil, err
			}
		}
		client := h.Client
		if client == nil {
			client = http.DefaultClient
		}
		return client.Do(req)
	}
	resp, err := send()
	if err == nil && resp.StatusCode == http.StatusUnauthorized && h.Authorizer != nil {
		if aerr := h.Authorizer.AddResponses(ctx, []*http.Response{resp}); aerr == nil {
			_ = resp.Body.Close()
			resp, err = send()
		}
	}
	if err != nil {
		cancel()
		return nil, fmt.Errorf("%s %s: %w", method, h.Host, err)
	}
	resp.Body = cancelOnClose{resp.Body, cancel}
	return resp, nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

// getJSON reads a JSON document from a public URL (Docker Hub's API).
func getJSON(ctx context.Context, u string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, registryTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("query Docker Hub: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return registryError(resp, "Docker Hub")
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(v)
}

// Search finds repositories: Docker Hub's search, or a registry's catalog filtered by query.
func (rb registryBrowser) Search(ctx context.Context, registry, query string) ([]RepoInfo, error) {
	reg, err := normRegistry(registry)
	if err != nil {
		return nil, err
	}
	query = strings.TrimSpace(query)
	if reg == DockerHub {
		if query == "" {
			return nil, fmt.Errorf("%w: enter a search term", errdefs.ErrInvalidArgument)
		}
		var res struct {
			Results []struct {
				Name        string `json:"repo_name"`
				Description string `json:"short_description"`
				Stars       int    `json:"star_count"`
				Pulls       int64  `json:"pull_count"`
				Official    bool   `json:"is_official"`
			} `json:"results"`
		}
		q := url.Values{"query": {query}, "page_size": {"50"}}
		if err := getJSON(ctx, hubBase()+"/v2/search/repositories/?"+q.Encode(), &res); err != nil {
			return nil, err
		}
		out := make([]RepoInfo, 0, len(res.Results))
		for _, r := range res.Results {
			out = append(out, RepoInfo{Name: r.Name, Description: r.Description, Stars: r.Stars, Pulls: r.Pulls, Official: r.Official})
		}
		return out, nil
	}
	h, err := rb.host(ctx, reg)
	if err != nil {
		return nil, err
	}
	resp, err := rb.do(ctx, h, http.MethodGet, "/_catalog?n=1000", nil, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, registryError(resp, "list repositories (open one by its name instead)")
	}
	var cat struct {
		Repositories []string `json:"repositories"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&cat); err != nil {
		return nil, fmt.Errorf("list repositories: %w", err)
	}
	q := strings.ToLower(query)
	out := []RepoInfo{}
	for _, name := range cat.Repositories {
		if q == "" || strings.Contains(strings.ToLower(name), q) {
			out = append(out, RepoInfo{Name: name})
		}
		if len(out) == maxSearchResults {
			break
		}
	}
	return out, nil
}

// Tags lists the tags of a repository, newest first on Docker Hub, by name elsewhere.
func (rb registryBrowser) Tags(ctx context.Context, registry, repo string) ([]TagInfo, error) {
	reg, err := normRegistry(registry)
	if err != nil {
		return nil, err
	}
	if repo, err = normRepo(reg, repo); err != nil {
		return nil, err
	}
	if reg == DockerHub {
		ns, name, _ := strings.Cut(repo, "/")
		var res struct {
			Results []struct {
				Name    string    `json:"name"`
				Digest  string    `json:"digest"`
				Size    int64     `json:"full_size"`
				Updated time.Time `json:"last_updated"`
			} `json:"results"`
		}
		u := fmt.Sprintf("%s/v2/namespaces/%s/repositories/%s/tags?page_size=100&ordering=last_updated", hubBase(), url.PathEscape(ns), url.PathEscape(name))
		if err := getJSON(ctx, u, &res); err != nil {
			return nil, err
		}
		out := make([]TagInfo, 0, len(res.Results))
		for _, t := range res.Results {
			updated := t.Updated
			ti := TagInfo{Name: t.Name, Digest: t.Digest, Size: t.Size}
			if !updated.IsZero() {
				ti.Updated = &updated
			}
			out = append(out, ti)
		}
		return out, nil
	}
	h, err := rb.host(ctx, reg)
	if err != nil {
		return nil, err
	}
	resp, err := rb.do(ctx, h, http.MethodGet, fmt.Sprintf("/%s/tags/list?n=%d", repo, maxTags), nil, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, registryError(resp, "list tags of "+repo)
	}
	var list struct {
		Tags []string `json:"tags"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&list); err != nil {
		return nil, fmt.Errorf("list tags of %s: %w", repo, err)
	}
	sort.Strings(list.Tags)
	out := make([]TagInfo, 0, len(list.Tags))
	for _, t := range list.Tags {
		out = append(out, TagInfo{Name: t})
	}
	return out, nil
}

type descriptor struct {
	MediaType string `json:"mediaType"`
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
	Platform  *struct {
		OS           string `json:"os"`
		Architecture string `json:"architecture"`
		Variant      string `json:"variant"`
	} `json:"platform"`
}

type manifestDoc struct {
	MediaType string       `json:"mediaType"`
	Config    descriptor   `json:"config"`
	Layers    []descriptor `json:"layers"`
	Manifests []descriptor `json:"manifests"`
}

// manifest reads a manifest by tag or digest: its bytes, media type and digest.
func (rb registryBrowser) manifest(ctx context.Context, h docker.RegistryHost, repo, ref string) ([]byte, string, string, error) {
	resp, err := rb.do(ctx, h, http.MethodGet, "/"+repo+"/manifests/"+ref, http.Header{"Accept": {manifestAccept}}, nil)
	if err != nil {
		return nil, "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", "", registryError(resp, "read "+repo+":"+ref)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestBytes+1))
	if err != nil {
		return nil, "", "", err
	}
	if len(body) > maxManifestBytes {
		return nil, "", "", fmt.Errorf("manifest of %s:%s is too large", repo, ref)
	}
	mt, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
	if mt == "" || mt == "application/json" {
		var m manifestDoc
		_ = json.Unmarshal(body, &m)
		mt = m.MediaType
	}
	digest := resp.Header.Get("Docker-Content-Digest")
	if digest == "" {
		sum := sha256.Sum256(body)
		digest = "sha256:" + hex.EncodeToString(sum[:])
	}
	return body, mt, digest, nil
}

func isIndex(mt string) bool {
	return mt == "application/vnd.oci.image.index.v1+json" || mt == "application/vnd.docker.distribution.manifest.list.v2+json"
}

// imageSize is the compressed size of an image manifest: its config and layers.
func imageSize(m manifestDoc) int64 {
	n := m.Config.Size
	for _, l := range m.Layers {
		n += l.Size
	}
	return n
}

// created reads the creation time from an image's config blob.
func (rb registryBrowser) created(ctx context.Context, h docker.RegistryHost, repo string, config descriptor) *time.Time {
	if config.Digest == "" || config.Size > maxManifestBytes {
		return nil
	}
	resp, err := rb.do(ctx, h, http.MethodGet, "/"+repo+"/blobs/"+config.Digest, nil, nil)
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var c struct {
		Created *time.Time `json:"created"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, maxManifestBytes)).Decode(&c) != nil {
		return nil
	}
	return c.Created
}

// Tag describes what a tag points to: a single image, or the images of each platform.
func (rb registryBrowser) Tag(ctx context.Context, registry, repo, tag string) (TagDetail, error) {
	reg, err := normRegistry(registry)
	if err != nil {
		return TagDetail{}, err
	}
	if repo, err = normRepo(reg, repo); err != nil {
		return TagDetail{}, err
	}
	if err := checkTag(tag); err != nil {
		return TagDetail{}, err
	}
	h, err := rb.host(ctx, reg)
	if err != nil {
		return TagDetail{}, err
	}
	body, mt, digest, err := rb.manifest(ctx, h, repo, tag)
	if err != nil {
		return TagDetail{}, err
	}
	var m manifestDoc
	if err := json.Unmarshal(body, &m); err != nil {
		return TagDetail{}, fmt.Errorf("manifest of %s:%s: %w", repo, tag, err)
	}
	out := TagDetail{Name: tag, Digest: digest, MediaType: mt}
	if !isIndex(mt) {
		out.Size = imageSize(m)
		out.Created = rb.created(ctx, h, repo, m.Config)
		return out, nil
	}
	for i, d := range m.Manifests {
		if d.Platform == nil || d.Platform.OS == "unknown" { // attestations
			continue
		}
		p := Platform{OS: d.Platform.OS, Architecture: d.Platform.Architecture, Variant: d.Platform.Variant, Digest: d.Digest}
		if i < maxPlatforms {
			if b, _, _, err := rb.manifest(ctx, h, repo, d.Digest); err == nil {
				var im manifestDoc
				if json.Unmarshal(b, &im) == nil {
					p.Size = imageSize(im)
					if out.Created == nil {
						out.Created = rb.created(ctx, h, repo, im.Config)
					}
				}
			}
		}
		out.Platforms = append(out.Platforms, p)
	}
	return out, nil
}

// DeleteTag deletes the manifest a tag points to, by digest, as the distribution API defines.
func (rb registryBrowser) DeleteTag(ctx context.Context, registry, repo, tag string) (string, error) {
	reg, err := normRegistry(registry)
	if err != nil {
		return "", err
	}
	if reg == DockerHub {
		return "", fmt.Errorf("%w: Docker Hub does not allow deleting tags through its registry API; use hub.docker.com", errdefs.ErrNotImplemented)
	}
	if repo, err = normRepo(reg, repo); err != nil {
		return "", err
	}
	if err := checkTag(tag); err != nil {
		return "", err
	}
	h, err := rb.host(ctx, reg)
	if err != nil {
		return "", err
	}
	_, _, digest, err := rb.manifest(ctx, h, repo, tag)
	if err != nil {
		return "", err
	}
	resp, err := rb.do(ctx, h, http.MethodDelete, "/"+repo+"/manifests/"+digest, nil, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusAccepted && resp.StatusCode != http.StatusOK {
		return "", registryError(resp, "delete "+repo+":"+tag)
	}
	return digest, nil
}

// Retag copies the manifest of tag under newTag, without moving any layer.
func (rb registryBrowser) Retag(ctx context.Context, registry, repo, tag, newTag string) error {
	reg, err := normRegistry(registry)
	if err != nil {
		return err
	}
	if repo, err = normRepo(reg, repo); err != nil {
		return err
	}
	for _, t := range []string{tag, newTag} {
		if err := checkTag(t); err != nil {
			return err
		}
	}
	h, err := rb.host(ctx, reg)
	if err != nil {
		return err
	}
	body, mt, _, err := rb.manifest(ctx, h, repo, tag)
	if err != nil {
		return err
	}
	if !slices.Contains(strings.Split(manifestAccept, ", "), mt) {
		return fmt.Errorf("%w: %s:%s has an unsupported manifest type %q", errdefs.ErrFailedPrecondition, repo, tag, mt)
	}
	resp, err := rb.do(ctx, h, http.MethodPut, "/"+repo+"/manifests/"+newTag, http.Header{"Content-Type": {mt}}, body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return registryError(resp, "tag "+repo+":"+newTag)
	}
	return nil
}
