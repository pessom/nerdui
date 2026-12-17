// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package deploypolicy

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/imagepolicy"
	"github.com/pessom/nerdui/internal/privileged"
	"github.com/pessom/nerdui/internal/runtime"
	"github.com/pessom/nerdui/internal/store"
)

func newService(t *testing.T, agent bool) *Service {
	t.Helper()
	st, err := store.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &Service{Store: st.Write(), Agent: agent}
}

func TestEffective(t *testing.T) {
	ctx := context.Background()
	s := newService(t, false)
	if e, err := s.Effective(ctx, "local"); err != nil || e.Images().Enabled() || e.Overridden {
		t.Fatalf("default = %+v, %v", e, err)
	}
	g, err := s.SetGlobal(ctx, Global{AllowedImages: []string{"nginx", "ghcr.io/acme/"}})
	if err != nil || !slices.Equal(g.AllowedImages, []string{"docker.io/library/nginx", "ghcr.io/acme"}) {
		t.Fatalf("SetGlobal = %+v, %v", g, err)
	}
	if _, err := s.SetGlobal(ctx, Global{AllowedImages: []string{"nginx:1"}}); !errdefs.IsInvalidArgument(err) {
		t.Fatalf("invalid pattern: %v", err)
	}
	if _, err := s.SetOverride(ctx, "dev", Override{AllowedImages: []string{}}); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Effective(ctx, "local"); !slices.Equal(e.AllowedImages, g.AllowedImages) || e.Overridden {
		t.Fatalf("local = %+v", e)
	}
	if e, _ := s.Effective(ctx, "dev"); e.Images().Enabled() || !e.Overridden {
		t.Fatalf("dev allows everything: %+v", e)
	}
	if err := s.DeleteOverride(ctx, "dev"); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Effective(ctx, "dev"); e.Overridden || !e.Images().Enabled() {
		t.Fatalf("dev follows the global policy again: %+v", e)
	}

	guard := s.Guard(func() string { return "local" }, privileged.Checker{Paths: privileged.SystemPaths})
	if err := guard(ctx, runtime.Deployment{Images: []string{"nginx:1.27", "ghcr.io/acme/app"}}); err != nil {
		t.Fatal(err)
	}
	if err := guard(ctx, runtime.Deployment{Images: []string{"redis"}}); !errors.Is(err, imagepolicy.ErrDenied) {
		t.Fatalf("redis: %v", err)
	}
}

func TestAgentEffective(t *testing.T) {
	ctx := context.Background()
	s := newService(t, true)
	// An agent that got nothing yet allows every image.
	if e, err := s.Effective(ctx, "edge"); err != nil || e.Images().Enabled() {
		t.Fatalf("default = %+v, %v", e, err)
	}
	if err := s.Receive(ctx, Effective{AllowedImages: []string{"alpine"}, Overridden: true}); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Effective(ctx, "ignored"); !slices.Equal(e.AllowedImages, []string{"docker.io/library/alpine"}) || !e.Overridden {
		t.Fatalf("received = %+v", e)
	}
	// The server's settings do not apply on an agent.
	if _, err := s.SetGlobal(ctx, Global{AllowedImages: []string{"nginx"}}); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Effective(ctx, "edge"); !slices.Equal(e.AllowedImages, []string{"docker.io/library/alpine"}) {
		t.Fatalf("agent = %+v", e)
	}
	if err := s.Receive(ctx, Effective{AllowedImages: []string{"https://x"}}); !errdefs.IsInvalidArgument(err) {
		t.Fatalf("invalid: %v", err)
	}
}
