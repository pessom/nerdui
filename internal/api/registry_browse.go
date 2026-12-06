// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/httpjson"
)

// Browsing registries (#50, #94, ADR-0066) with the host's logins: reading needs
// registries:read, deleting and retagging change the registry and need registries:write.
func (h *Handler) registryBrowseRoutes(r chi.Router, g *authz.Guard) {
	r.Method(http.MethodGet, "/registries/browse/search", g.Protect(authz.RegistriesRead, h.searchRegistry))
	r.Method(http.MethodGet, "/registries/browse/tags", g.Protect(authz.RegistriesRead, h.registryTags))
	r.Method(http.MethodGet, "/registries/browse/tag", g.Protect(authz.RegistriesRead, h.registryTag))
	r.Method(http.MethodDelete, "/registries/browse/tag", g.Protect(authz.RegistriesWrite, h.deleteRegistryTag))
	r.Method(http.MethodPost, "/registries/browse/retag", g.Protect(authz.RegistriesWrite, h.retagRegistry))
}

// GET /api/v1/environments/{env}/registries/browse/search?registry=&q=
func (h *Handler) searchRegistry(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	repos, err := EnvFrom(r.Context()).Runtime.RegistryBrowser().Search(r.Context(), q.Get("registry"), q.Get("q"))
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]any{"repositories": repos})
}

// GET /api/v1/environments/{env}/registries/browse/tags?registry=&repository=
func (h *Handler) registryTags(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	tags, err := EnvFrom(r.Context()).Runtime.RegistryBrowser().Tags(r.Context(), q.Get("registry"), q.Get("repository"))
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]any{"tags": tags})
}

// GET /api/v1/environments/{env}/registries/browse/tag?registry=&repository=&tag=
func (h *Handler) registryTag(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d, err := EnvFrom(r.Context()).Runtime.RegistryBrowser().Tag(r.Context(), q.Get("registry"), q.Get("repository"), q.Get("tag"))
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, d)
}

// DELETE /api/v1/environments/{env}/registries/browse/tag?registry=&repository=&tag=
func (h *Handler) deleteRegistryTag(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	digest, err := EnvFrom(r.Context()).Runtime.RegistryBrowser().DeleteTag(r.Context(), q.Get("registry"), q.Get("repository"), q.Get("tag"))
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	h.log().Info("registry tag deleted", "registry", q.Get("registry"), "repository", q.Get("repository"),
		"tag", q.Get("tag"), "digest", digest, "user", principalName(r))
	httpjson.Write(w, http.StatusOK, map[string]string{"digest": digest})
}

// RetagRequest copies a tag under a new name in the same repository.
type RetagRequest struct {
	Registry   string `json:"registry"`
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	NewTag     string `json:"newTag"`
}

// POST /api/v1/environments/{env}/registries/browse/retag
func (h *Handler) retagRegistry(w http.ResponseWriter, r *http.Request) {
	var in RetagRequest
	if !httpjson.Decode(w, r, &in) {
		return
	}
	if err := EnvFrom(r.Context()).Runtime.RegistryBrowser().Retag(r.Context(), in.Registry, in.Repository, in.Tag, in.NewTag); err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	h.log().Info("registry tag copied", "registry", in.Registry, "repository", in.Repository,
		"tag", in.Tag, "new_tag", in.NewTag, "user", principalName(r))
	w.WriteHeader(http.StatusNoContent)
}
