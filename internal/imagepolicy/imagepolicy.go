// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

// Package imagepolicy decides which images may be deployed (#95, ADR-0077): an allowlist of
// registries and repositories, checked before an image is pulled or a container or stack is
// created from it.
package imagepolicy

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/containerd/errdefs"
	"github.com/distribution/reference"
)

// MaxPatterns limits the allowlist.
const MaxPatterns = 200

// Policy is the allowlist of an environment. An empty list allows every image.
type Policy struct {
	// Allowed are patterns of image repositories: a registry ("ghcr.io"), a namespace
	// ("ghcr.io/acme") or a repository ("docker.io/library/nginx"), each also allowing the
	// repositories below it; a segment may use * and ? ("ghcr.io/acme-*"). Docker Hub names may
	// be short: "nginx" is docker.io/library/nginx, "acme/app" docker.io/acme/app.
	Allowed []string `json:"allowed"`
}

// Enabled reports whether the policy restricts images.
func (p Policy) Enabled() bool { return len(p.Allowed) > 0 }

// ErrDenied is returned for an image the policy does not allow; it is a permission error
// (errdefs.IsPermissionDenied).
var ErrDenied = errors.New("image not allowed")

// deniedError names the images refused, matching ErrDenied and errdefs.ErrPermissionDenied.
type deniedError struct{ msg string }

func (e deniedError) Error() string   { return e.msg }
func (e deniedError) Unwrap() []error { return []error{ErrDenied, errdefs.ErrPermissionDenied} }

func denied(repos, allowed []string) error {
	verb, it := "is", "it"
	if len(repos) > 1 {
		verb, it = "are", "them"
	}
	return deniedError{fmt.Sprintf("%s %s not in the allowed images of this environment (%s); "+
		"an administrator can allow %s under Server settings",
		strings.Join(repos, ", "), verb, strings.Join(allowed, ", "), it)}
}

// Normalize validates patterns and returns them in their full form ("nginx" becomes
// "docker.io/library/nginx"), without duplicates, in the given order.
func Normalize(patterns []string) ([]string, error) {
	if len(patterns) > MaxPatterns {
		return nil, fmt.Errorf("%w: at most %d allowed images", errdefs.ErrInvalidArgument, MaxPatterns)
	}
	out := make([]string, 0, len(patterns))
	for _, raw := range patterns {
		p, err := normalizePattern(raw)
		if err != nil {
			return nil, fmt.Errorf("%w: allowed image %q: %w", errdefs.ErrInvalidArgument, raw, err)
		}
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out, nil
}

func normalizePattern(raw string) (string, error) {
	p := strings.TrimSuffix(strings.TrimSpace(raw), "/")
	switch {
	case p == "":
		return "", errors.New("empty")
	case strings.Contains(p, "://"):
		return "", errors.New("no scheme: write the registry host, e.g. ghcr.io/acme")
	case strings.ContainsAny(p, "@ \t"):
		return "", errors.New("a repository, without a digest")
	}
	segs := strings.Split(p, "/")
	for _, s := range segs {
		if s == "" {
			return "", errors.New("empty path segment")
		}
		if _, err := path.Match(s, ""); err != nil {
			return "", fmt.Errorf("invalid pattern %q", s)
		}
	}
	if p == "*" || p == "**" {
		return "", errors.New("leave the list empty to allow every image")
	}
	if last := segs[len(segs)-1]; strings.Contains(last, ":") && (len(segs) > 1 || !isHostPort(last)) {
		return "", errors.New("a repository, without a tag")
	}
	if !isDomain(segs[0]) {
		// A Docker Hub name, as reference.ParseNormalizedNamed reads it.
		if len(segs) == 1 {
			segs = []string{"library", segs[0]}
		}
		segs = append([]string{"docker.io"}, segs...)
	}
	segs[0] = strings.ToLower(segs[0])
	if segs[0] == "index.docker.io" || segs[0] == "registry-1.docker.io" {
		segs[0] = "docker.io"
	}
	if segs[0] == "*" {
		return "", errors.New("the registry cannot be *: leave the list empty to allow every image")
	}
	return strings.Join(segs, "/"), nil
}

// isHostPort reports whether s, a pattern of one segment, is a registry host with a port, e.g.
// "localhost:5000" or "registry.example.com:5000", rather than a name with a tag ("nginx:1").
func isHostPort(s string) bool {
	host, port, _ := strings.Cut(s, ":")
	return (strings.Contains(host, ".") || host == "localhost") && port != "" && strings.Trim(port, "0123456789") == ""
}

// isDomain reports whether the first segment of a name is a registry host, as in
// reference.ParseNormalizedNamed: it has a dot or a port, or is localhost.
func isDomain(s string) bool {
	return strings.ContainsAny(s, ".:") || s == "localhost" || strings.ToLower(s) != s
}

// Repository returns the full repository of an image reference, e.g.
// "docker.io/library/nginx" for "nginx:1.27".
func Repository(ref string) (string, error) {
	named, err := reference.ParseNormalizedNamed(ref)
	if err != nil {
		return "", fmt.Errorf("%w: invalid image reference %q", errdefs.ErrInvalidArgument, ref)
	}
	return named.Name(), nil
}

// Allows reports whether the policy allows the repository of ref.
func (p Policy) Allows(ref string) (bool, error) {
	if !p.Enabled() {
		return true, nil
	}
	repo, err := Repository(ref)
	if err != nil {
		return false, err
	}
	segs := strings.Split(repo, "/")
	for _, pat := range p.Allowed {
		if matches(strings.Split(pat, "/"), segs) {
			return true, nil
		}
	}
	return false, nil
}

// matches reports whether the pattern segments are a prefix of the repository's.
func matches(pat, repo []string) bool {
	if len(pat) > len(repo) {
		return false
	}
	for i, s := range pat {
		if ok, _ := path.Match(s, repo[i]); !ok {
			return false
		}
	}
	return true
}

// Check returns ErrDenied, with the image and how to allow it, for an image the policy does
// not allow.
func (p Policy) Check(ref string) error {
	ok, err := p.Allows(ref)
	if err != nil || ok {
		return err
	}
	repo, _ := Repository(ref)
	return denied([]string{repo}, p.Allowed)
}

// CheckAll checks several images, e.g. the services of a stack, and reports every denied one.
func (p Policy) CheckAll(refs []string) error {
	if !p.Enabled() {
		return nil
	}
	var refused []string
	for _, ref := range refs {
		ok, err := p.Allows(ref)
		if err != nil {
			return err
		}
		if !ok {
			repo, _ := Repository(ref)
			if !slices.Contains(refused, repo) {
				refused = append(refused, repo)
			}
		}
	}
	if len(refused) == 0 {
		return nil
	}
	return denied(refused, p.Allowed)
}
