// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"github.com/containerd/errdefs"
	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/envgroups"
	"github.com/pessom/nerdui/internal/httpjson"
)

// EnvironmentGroup is a group with its current members (#103, ADR-0069).
type EnvironmentGroup struct {
	envgroups.Group
	// Members are the existing environments in the group now: the chosen ones of a static
	// group, those with the tags of a dynamic group.
	Members []string `json:"members"`
}

// EnvironmentGroupRequest creates or changes a group.
type EnvironmentGroupRequest struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Kind         string   `json:"kind"`
	Environments []string `json:"environments"`
	Tags         []string `json:"tags"`
	MatchAll     bool     `json:"matchAll"`
}

// EnvironmentTags replaces the tags of an environment.
type EnvironmentTags struct {
	Tags []string `json:"tags"`
}

func (h *Handler) environmentGroupRoutes(r chi.Router, g *authz.Guard) {
	r.Method(http.MethodGet, "/environment-groups", g.Protect(authz.SystemRead, h.listEnvironmentGroups))
	r.Method(http.MethodPost, "/environment-groups", g.Protect(authz.EnvironmentsWrite, h.createEnvironmentGroup))
	r.Method(http.MethodGet, "/environment-groups/{id}", g.Protect(authz.SystemRead, h.getEnvironmentGroup))
	r.Method(http.MethodPut, "/environment-groups/{id}", g.Protect(authz.EnvironmentsWrite, h.updateEnvironmentGroup))
	r.Method(http.MethodDelete, "/environment-groups/{id}", g.Protect(authz.EnvironmentsWrite, h.deleteEnvironmentGroup))
	r.Method(http.MethodPost, "/environment-groups/{id}/deploy", g.Protect(authz.StacksDeploy, h.deployGroup(g)))
	r.Method(http.MethodPost, "/environment-groups/{id}/script", g.Protect(authz.HostExec, h.runGroupScript))
	r.Method(http.MethodPost, "/environment-groups/{id}/schedules", g.Protect(authz.SettingsWrite, h.createGroupSchedules))
}

func (h *Handler) groupsOrFail(w http.ResponseWriter) bool {
	if h.Groups == nil {
		httpjson.WriteError(w, http.StatusNotImplemented, httpjson.CodeUnavailable, "environment groups are disabled")
		return false
	}
	return true
}

// environmentIDs lists every environment: the local one (when served) and the stored ones.
func (h *Handler) environmentIDs(ctx context.Context) ([]string, error) {
	var ids []string
	for _, e := range h.Envs.List() {
		ids = append(ids, e.ID)
	}
	if h.EnvStore != nil {
		stored, err := h.EnvStore.ListEnvironments(ctx)
		if err != nil {
			return nil, err
		}
		for _, e := range stored {
			ids = append(ids, e.ID)
		}
	}
	return ids, nil
}

// withTags sets the tags of environments.
func (h *Handler) withTags(ctx context.Context, envs []Environment) error {
	if h.Groups == nil {
		return nil
	}
	tags, err := h.Groups.Tags(ctx)
	if err != nil {
		return err
	}
	for i := range envs {
		if t, ok := tags[envs[i].ID]; ok {
			envs[i].Tags = t
		}
	}
	return nil
}

// groupMembers returns a group and its environments now.
func (h *Handler) groupMembers(ctx context.Context, id int64) (envgroups.Group, []string, error) {
	if h.Groups == nil {
		return envgroups.Group{}, nil, fmt.Errorf("%w: environment groups are disabled", errdefs.ErrNotImplemented)
	}
	g, err := h.Groups.Get(ctx, id)
	if err != nil {
		return g, nil, err
	}
	views, err := h.groupViews(ctx, []envgroups.Group{g})
	if err != nil {
		return g, nil, err
	}
	return g, views[0].Members, nil
}

func (h *Handler) groupViews(ctx context.Context, groups []envgroups.Group) ([]EnvironmentGroup, error) {
	ids, err := h.environmentIDs(ctx)
	if err != nil {
		return nil, err
	}
	tags, err := h.Groups.Tags(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]EnvironmentGroup, 0, len(groups))
	for _, g := range groups {
		out = append(out, EnvironmentGroup{Group: g, Members: envgroups.Members(g, ids, tags)})
	}
	return out, nil
}

func groupID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: group %q not found", errdefs.ErrNotFound, chi.URLParam(r, "id"))
	}
	return id, nil
}

func (h *Handler) listEnvironmentGroups(w http.ResponseWriter, r *http.Request) {
	if !h.groupsOrFail(w) {
		return
	}
	groups, err := h.Groups.List(r.Context())
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	out, err := h.groupViews(r.Context(), groups)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]any{"groups": out})
}

func (h *Handler) getEnvironmentGroup(w http.ResponseWriter, r *http.Request) {
	if !h.groupsOrFail(w) {
		return
	}
	id, err := groupID(r)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	g, members, err := h.groupMembers(r.Context(), id)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, EnvironmentGroup{Group: g, Members: members})
}

// knownEnvironment reports whether an environment exists, for static groups.
func (h *Handler) knownEnvironment(ctx context.Context) (func(string) bool, error) {
	ids, err := h.environmentIDs(ctx)
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, id := range ids {
		set[id] = true
	}
	return func(id string) bool { return set[id] }, nil
}

func (h *Handler) saveEnvironmentGroup(w http.ResponseWriter, r *http.Request, id int64) {
	var req EnvironmentGroupRequest
	if !httpjson.Decode(w, r, &req) {
		return
	}
	ctx := r.Context()
	known, err := h.knownEnvironment(ctx)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	in := envgroups.Group{
		Name: req.Name, Description: req.Description, Kind: req.Kind,
		Environments: req.Environments, Tags: req.Tags, MatchAll: req.MatchAll,
	}
	var g envgroups.Group
	status := http.StatusOK
	if id == 0 {
		s, _ := auth.SubjectFromRequest(r)
		g, err = h.Groups.Create(ctx, in, s.Username, known)
		status = http.StatusCreated
	} else {
		g, err = h.Groups.Update(ctx, id, in, known)
	}
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	views, err := h.groupViews(ctx, []envgroups.Group{g})
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, status, views[0])
}

func (h *Handler) createEnvironmentGroup(w http.ResponseWriter, r *http.Request) {
	if h.groupsOrFail(w) {
		h.saveEnvironmentGroup(w, r, 0)
	}
}

func (h *Handler) updateEnvironmentGroup(w http.ResponseWriter, r *http.Request) {
	if !h.groupsOrFail(w) {
		return
	}
	id, err := groupID(r)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	h.saveEnvironmentGroup(w, r, id)
}

func (h *Handler) deleteEnvironmentGroup(w http.ResponseWriter, r *http.Request) {
	if !h.groupsOrFail(w) {
		return
	}
	id, err := groupID(r)
	if err == nil {
		err = h.Groups.Delete(r.Context(), id)
	}
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// putEnvironmentTags replaces the tags of an environment, local or remote.
func (h *Handler) putEnvironmentTags(w http.ResponseWriter, r *http.Request) {
	if !h.groupsOrFail(w) {
		return
	}
	var req EnvironmentTags
	if !httpjson.Decode(w, r, &req) {
		return
	}
	tags, err := h.Groups.SetTags(r.Context(), EnvFrom(r.Context()).ID, req.Tags)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, EnvironmentTags{Tags: tags})
}

// statusTags sets the tags of an environment's status; the status is still useful without.
func (h *Handler) statusTags(ctx context.Context, st *EnvironmentStatus) {
	one := []Environment{st.Environment}
	if err := h.withTags(ctx, one); err != nil {
		h.Logger.Warn("environment tags", "environment", st.ID, "error", err)
		return
	}
	st.Environment = one[0]
}
