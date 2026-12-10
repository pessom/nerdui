// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package envgroups

import (
	"context"
	"slices"
	"testing"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/store"
)

func newService(t *testing.T) *Service {
	t.Helper()
	st, err := store.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &Service{Store: st}
}

func TestNormalizeTags(t *testing.T) {
	got, err := NormalizeTags([]string{" Prod ", "region=eu", "prod", "", "a.b_c:d-e"})
	if err != nil || !slices.Equal(got, []string{"a.b_c:d-e", "prod", "region=eu"}) {
		t.Fatalf("NormalizeTags = %v, %v", got, err)
	}
	for _, bad := range [][]string{{"-x"}, {"with space"}, {"ü"}} {
		if _, err := NormalizeTags(bad); !errdefs.IsInvalidArgument(err) {
			t.Errorf("NormalizeTags(%q) err = %v", bad, err)
		}
	}
	many := make([]string, MaxTags+1)
	for i := range many {
		many[i] = string(rune('a'+i%26)) + string(rune('a'+i/26))
	}
	if _, err := NormalizeTags(many); !errdefs.IsInvalidArgument(err) {
		t.Errorf("too many tags err = %v", err)
	}
}

func TestGroups(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	known := func(e string) bool { return e == "local" || e == "edge-1" || e == "edge-2" }

	if _, err := s.SetTags(ctx, "local", []string{"prod", "eu"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetTags(ctx, "edge-1", []string{"prod"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetTags(ctx, "edge-2", []string{"eu", "staging"}); err != nil {
		t.Fatal(err)
	}
	tags, err := s.Tags(ctx)
	if err != nil || !slices.Equal(tags["local"], []string{"eu", "prod"}) {
		t.Fatalf("tags = %v, %v", tags, err)
	}

	static, err := s.Create(ctx, Group{Name: "Edge", Kind: KindStatic, Environments: []string{"edge-2", "edge-1", "edge-1"}, Tags: []string{"x"}}, "admin", known)
	if err != nil || !slices.Equal(static.Environments, []string{"edge-1", "edge-2"}) || len(static.Tags) != 0 || static.CreatedBy != "admin" {
		t.Fatalf("static = %+v, %v", static, err)
	}
	if _, err := s.Create(ctx, Group{Name: "edge", Kind: KindStatic}, "admin", known); !errdefs.IsAlreadyExists(err) {
		t.Fatalf("duplicate name err = %v", err)
	}
	if _, err := s.Create(ctx, Group{Name: "x", Kind: KindStatic, Environments: []string{"nope"}}, "admin", known); !errdefs.IsInvalidArgument(err) {
		t.Fatalf("unknown environment err = %v", err)
	}
	if _, err := s.Create(ctx, Group{Name: "x", Kind: KindDynamic}, "admin", known); !errdefs.IsInvalidArgument(err) {
		t.Fatalf("dynamic without tags err = %v", err)
	}
	if _, err := s.Create(ctx, Group{Name: "x", Kind: "other"}, "admin", known); !errdefs.IsInvalidArgument(err) {
		t.Fatalf("bad kind err = %v", err)
	}

	anyTag, err := s.Create(ctx, Group{Name: "Prod or EU", Kind: KindDynamic, Tags: []string{"PROD", "eu"}}, "admin", known)
	if err != nil {
		t.Fatal(err)
	}
	envs := []string{"local", "edge-1", "edge-2"}
	if got := Members(anyTag, envs, tags); !slices.Equal(got, envs) {
		t.Fatalf("any members = %v", got)
	}
	anyTag.MatchAll = true
	allTags, err := s.Update(ctx, anyTag.ID, anyTag, known)
	if err != nil || !allTags.MatchAll {
		t.Fatalf("update = %+v, %v", allTags, err)
	}
	if got := Members(allTags, envs, tags); !slices.Equal(got, []string{"local"}) {
		t.Fatalf("all members = %v", got)
	}
	if got := Members(static, envs, tags); !slices.Equal(got, []string{"edge-1", "edge-2"}) {
		t.Fatalf("static members = %v", got)
	}

	// Removing an environment forgets its tags and memberships.
	if err := s.ForgetEnvironment(ctx, "edge-1"); err != nil {
		t.Fatal(err)
	}
	static, _ = s.Get(ctx, static.ID)
	tags, _ = s.Tags(ctx)
	if !slices.Equal(static.Environments, []string{"edge-2"}) || tags["edge-1"] != nil {
		t.Fatalf("after forget: group %v, tags %v", static.Environments, tags)
	}

	if _, err := s.Update(ctx, 999, static, known); !errdefs.IsNotFound(err) {
		t.Fatalf("update missing err = %v", err)
	}
	if err := s.Delete(ctx, static.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, static.ID); !errdefs.IsNotFound(err) {
		t.Fatalf("delete twice err = %v", err)
	}
	list, _ := s.List(ctx)
	if len(list) != 1 || list[0].Name != "Prod or EU" {
		t.Fatalf("list = %+v", list)
	}
}
