// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

// Package envgroups keeps the tags of environments and the groups of environments (#103,
// ADR-0069): static groups list their environments, dynamic groups take every environment
// with their tags. Operations on many hosts (#104, #105, #106) target a group.
package envgroups

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/store"
	"github.com/pessom/nerdui/internal/store/db"
)

// Kinds of groups.
const (
	KindStatic  = "static"
	KindDynamic = "dynamic"
)

// Limits.
const (
	MaxTags         = 20
	MaxGroupMembers = 500
	maxName         = 100
	maxDescription  = 500
)

var tagRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._:=-]{0,62}$`)

// Group is a group of environments.
type Group struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Kind        string `json:"kind"`
	// Environments are the chosen environments of a static group.
	Environments []string `json:"environments"`
	// Tags select the environments of a dynamic group: any of them, or all with MatchAll.
	Tags      []string  `json:"tags"`
	MatchAll  bool      `json:"matchAll"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Service stores tags and groups.
type Service struct {
	Store *store.Store
	Now   func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// NormalizeTags lowercases, sorts and deduplicates tags and checks them.
func NormalizeTags(tags []string) ([]string, error) {
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" {
			continue
		}
		if !tagRe.MatchString(t) {
			return nil, fmt.Errorf("%w: tag %q: use lowercase letters, digits and . _ : = -, at most 63 characters",
				errdefs.ErrInvalidArgument, t)
		}
		out = append(out, t)
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) > MaxTags {
		return nil, fmt.Errorf("%w: at most %d tags", errdefs.ErrInvalidArgument, MaxTags)
	}
	return out, nil
}

// Tags returns the tags of every environment that has some.
func (s *Service) Tags(ctx context.Context) (map[string][]string, error) {
	rows, err := s.Store.Read().ListEnvironmentTags(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, r := range rows {
		out[r.EnvironmentID] = append(out[r.EnvironmentID], r.Tag)
	}
	return out, nil
}

// SetTags replaces the tags of an environment and returns them normalized.
func (s *Service) SetTags(ctx context.Context, env string, tags []string) ([]string, error) {
	tags, err := NormalizeTags(tags)
	if err != nil {
		return nil, err
	}
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := q.DeleteEnvironmentTags(ctx, env); err != nil {
			return err
		}
		for _, t := range tags {
			if err := q.AddEnvironmentTag(ctx, db.AddEnvironmentTagParams{EnvironmentID: env, Tag: t}); err != nil {
				return err
			}
		}
		return nil
	})
	return tags, err
}

// ForgetEnvironment removes a removed environment's tags and memberships.
func (s *Service) ForgetEnvironment(ctx context.Context, env string) error {
	return s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := q.DeleteEnvironmentTags(ctx, env); err != nil {
			return err
		}
		return q.RemoveEnvironmentFromGroups(ctx, env)
	})
}

// List returns every group.
func (s *Service) List(ctx context.Context) ([]Group, error) {
	q := s.Store.Read()
	rows, err := q.ListEnvironmentGroups(ctx)
	if err != nil {
		return nil, err
	}
	members, err := q.ListEnvironmentGroupMembers(ctx)
	if err != nil {
		return nil, err
	}
	tags, err := q.ListEnvironmentGroupTags(ctx)
	if err != nil {
		return nil, err
	}
	envs := map[int64][]string{}
	for _, m := range members {
		envs[m.GroupID] = append(envs[m.GroupID], m.EnvironmentID)
	}
	gtags := map[int64][]string{}
	for _, t := range tags {
		gtags[t.GroupID] = append(gtags[t.GroupID], t.Tag)
	}
	out := make([]Group, 0, len(rows))
	for _, r := range rows {
		out = append(out, toGroup(r, envs[r.ID], gtags[r.ID]))
	}
	return out, nil
}

// Get returns a group.
func (s *Service) Get(ctx context.Context, id int64) (Group, error) {
	groups, err := s.List(ctx)
	if err != nil {
		return Group{}, err
	}
	for _, g := range groups {
		if g.ID == id {
			return g, nil
		}
	}
	return Group{}, fmt.Errorf("%w: group %d", errdefs.ErrNotFound, id)
}

func toGroup(r db.EnvironmentGroup, envs, tags []string) Group {
	if envs == nil {
		envs = []string{}
	}
	if tags == nil {
		tags = []string{}
	}
	return Group{
		ID: r.ID, Name: r.Name, Description: r.Description, Kind: r.Kind, Environments: envs, Tags: tags,
		MatchAll: r.MatchAll != 0, CreatedBy: r.CreatedBy,
		CreatedAt: time.Unix(r.CreatedAt, 0).UTC(), UpdatedAt: time.Unix(r.UpdatedAt, 0).UTC(),
	}
}

// normalize checks a group; known reports whether an environment exists.
func normalize(g *Group, known func(string) bool) error {
	g.Name = strings.TrimSpace(g.Name)
	g.Description = strings.TrimSpace(g.Description)
	if g.Name == "" || len(g.Name) > maxName {
		return fmt.Errorf("%w: the name is required (at most %d characters)", errdefs.ErrInvalidArgument, maxName)
	}
	if len(g.Description) > maxDescription {
		return fmt.Errorf("%w: the description is at most %d characters", errdefs.ErrInvalidArgument, maxDescription)
	}
	switch g.Kind {
	case KindStatic:
		envs := slices.Clone(g.Environments)
		slices.Sort(envs)
		envs = slices.Compact(envs)
		if len(envs) > MaxGroupMembers {
			return fmt.Errorf("%w: at most %d environments", errdefs.ErrInvalidArgument, MaxGroupMembers)
		}
		for _, e := range envs {
			if !known(e) {
				return fmt.Errorf("%w: environment %q does not exist", errdefs.ErrInvalidArgument, e)
			}
		}
		g.Environments, g.Tags, g.MatchAll = envs, []string{}, false
	case KindDynamic:
		tags, err := NormalizeTags(g.Tags)
		if err != nil {
			return err
		}
		if len(tags) == 0 {
			return fmt.Errorf("%w: a dynamic group needs at least one tag", errdefs.ErrInvalidArgument)
		}
		g.Tags, g.Environments = tags, []string{}
	default:
		return fmt.Errorf("%w: kind must be static or dynamic", errdefs.ErrInvalidArgument)
	}
	return nil
}

// Create adds a group; known reports whether an environment exists.
func (s *Service) Create(ctx context.Context, g Group, user string, known func(string) bool) (Group, error) {
	if err := normalize(&g, known); err != nil {
		return Group{}, err
	}
	var id int64
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		row, err := q.CreateEnvironmentGroup(ctx, db.CreateEnvironmentGroupParams{
			Name: g.Name, Description: g.Description, Kind: g.Kind, MatchAll: boolInt(g.MatchAll),
			CreatedBy: user, Now: s.now().Unix(),
		})
		if err != nil {
			return err
		}
		id = row.ID
		return setParts(ctx, q, id, g)
	})
	if err != nil {
		return Group{}, conflict(err, g.Name)
	}
	return s.Get(ctx, id)
}

// Update changes a group.
func (s *Service) Update(ctx context.Context, id int64, g Group, known func(string) bool) (Group, error) {
	if err := normalize(&g, known); err != nil {
		return Group{}, err
	}
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		if _, err := q.UpdateEnvironmentGroup(ctx, db.UpdateEnvironmentGroupParams{
			ID: id, Name: g.Name, Description: g.Description, Kind: g.Kind, MatchAll: boolInt(g.MatchAll), Now: s.now().Unix(),
		}); err != nil {
			return err
		}
		if err := q.DeleteEnvironmentGroupMembers(ctx, id); err != nil {
			return err
		}
		if err := q.DeleteEnvironmentGroupTags(ctx, id); err != nil {
			return err
		}
		return setParts(ctx, q, id, g)
	})
	if store.IsNotFound(err) {
		return Group{}, fmt.Errorf("%w: group %d", errdefs.ErrNotFound, id)
	}
	if err != nil {
		return Group{}, conflict(err, g.Name)
	}
	return s.Get(ctx, id)
}

// Delete removes a group.
func (s *Service) Delete(ctx context.Context, id int64) error {
	n, err := s.Store.Write().DeleteEnvironmentGroup(ctx, id)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: group %d", errdefs.ErrNotFound, id)
	}
	return nil
}

func setParts(ctx context.Context, q *db.Queries, id int64, g Group) error {
	for _, e := range g.Environments {
		if err := q.AddEnvironmentGroupMember(ctx, db.AddEnvironmentGroupMemberParams{GroupID: id, EnvironmentID: e}); err != nil {
			return err
		}
	}
	for _, t := range g.Tags {
		if err := q.AddEnvironmentGroupTag(ctx, db.AddEnvironmentGroupTagParams{GroupID: id, Tag: t}); err != nil {
			return err
		}
	}
	return nil
}

func conflict(err error, name string) error {
	if store.IsUniqueViolation(err) {
		return fmt.Errorf("%w: a group named %q already exists", errdefs.ErrAlreadyExists, name)
	}
	return err
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// Members returns the environments of a group among envs (every existing environment, in
// the order to keep), given the tags of each environment.
func Members(g Group, envs []string, tags map[string][]string) []string {
	out := []string{}
	for _, e := range envs {
		if g.Kind == KindStatic {
			if slices.Contains(g.Environments, e) {
				out = append(out, e)
			}
			continue
		}
		have := tags[e]
		matched := 0
		for _, t := range g.Tags {
			if slices.Contains(have, t) {
				matched++
			}
		}
		if matched > 0 && (!g.MatchAll || matched == len(g.Tags)) {
			out = append(out, e)
		}
	}
	return out
}
