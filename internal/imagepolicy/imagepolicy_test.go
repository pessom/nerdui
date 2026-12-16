// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package imagepolicy

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/containerd/errdefs"
)

func TestNormalize(t *testing.T) {
	got, err := Normalize([]string{"nginx", "acme/app", "ghcr.io/acme/", "GHCR.IO/acme", "index.docker.io/library", "localhost:5000", "ghcr.io/acme-*", "nginx"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"docker.io/library/nginx", "docker.io/acme/app", "ghcr.io/acme", "docker.io/library", "localhost:5000", "ghcr.io/acme-*"}
	if !slices.Equal(got, want) {
		t.Fatalf("Normalize = %q, want %q", got, want)
	}
	for _, bad := range []string{"", " ", "https://ghcr.io", "nginx:1.27", "nginx:1", "ghcr.io/acme/app:latest", "nginx@sha256:abc", "ghcr.io//x", "*", "ghcr.io/[x"} {
		if _, err := Normalize([]string{bad}); !errdefs.IsInvalidArgument(err) {
			t.Errorf("Normalize(%q) = %v, want an invalid argument", bad, err)
		}
	}
	if _, err := Normalize(make([]string, MaxPatterns+1)); err == nil {
		t.Error("too many patterns accepted")
	}
}

func TestAllows(t *testing.T) {
	allowed, err := Normalize([]string{"nginx", "ghcr.io/acme", "registry.example.com:5000", "quay.io/*/tools"})
	if err != nil {
		t.Fatal(err)
	}
	p := Policy{Allowed: allowed}
	for ref, want := range map[string]bool{
		"nginx":             true,
		"nginx:1.27-alpine": true,
		"docker.io/library/nginx@sha256:" + strings.Repeat("a", 64): true,
		"nginxinc/nginx-unprivileged":                               false,
		"library/nginx-extra":                                       false, // whole segments only
		"ghcr.io/acme/app:1":                                        true,
		"ghcr.io/acme/team/app":                                     true,
		"ghcr.io/acmex/app":                                         false,
		"ghcr.io/other/app":                                         false,
		"registry.example.com:5000/x/y":                             true,
		"registry.example.com/x":                                    false, // another port
		"quay.io/team/tools":                                        true,
		"quay.io/team/tools/sub":                                    true,
		"quay.io/team/other":                                        false,
		"alpine":                                                    false,
	} {
		got, err := p.Allows(ref)
		if err != nil || got != want {
			t.Errorf("Allows(%q) = %v, %v; want %v", ref, got, err, want)
		}
	}
	if _, err := p.Allows("Not A Ref"); !errdefs.IsInvalidArgument(err) {
		t.Errorf("invalid reference: %v", err)
	}
	if ok, err := (Policy{}).Allows("anything/at:all"); !ok || err != nil {
		t.Error("an empty policy must allow every image")
	}
}

func TestCheck(t *testing.T) {
	p := Policy{Allowed: []string{"ghcr.io/acme"}}
	if err := p.Check("ghcr.io/acme/app"); err != nil {
		t.Fatal(err)
	}
	err := p.Check("alpine:3")
	if !errors.Is(err, ErrDenied) || !errdefs.IsPermissionDenied(err) || !strings.Contains(err.Error(), "docker.io/library/alpine is not") {
		t.Fatalf("Check = %v", err)
	}
	err = p.CheckAll([]string{"ghcr.io/acme/a", "alpine", "redis", "alpine:3"})
	if !errors.Is(err, ErrDenied) || !strings.Contains(err.Error(), "docker.io/library/alpine, docker.io/library/redis are not") {
		t.Fatalf("CheckAll = %v", err)
	}
	if err := (Policy{}).CheckAll([]string{"x"}); err != nil {
		t.Fatal(err)
	}
}
