// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/containerd/errdefs"
	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/httpjson"
	"github.com/pessom/nerdui/internal/secretstores"
)

// External secret stores (#36, ADR-0079), kept by the server.

func (h *Handler) secretStoreRoutes(r chi.Router, g *authz.Guard) {
	if h.SecretStores == nil {
		return
	}
	r.Method(http.MethodGet, "/secret-stores", g.Protect(authz.SettingsRead, h.listSecretStores))
	r.Method(http.MethodPost, "/secret-stores", g.Protect(authz.SettingsWrite, h.createSecretStore))
	r.Method(http.MethodPut, "/secret-stores/{id}", g.Protect(authz.SettingsWrite, h.updateSecretStore))
	r.Method(http.MethodDelete, "/secret-stores/{id}", g.Protect(authz.SettingsWrite, h.deleteSecretStore))
	r.Method(http.MethodPost, "/secret-stores/{id}/check", g.Protect(authz.SettingsWrite, h.checkSecretStore))
}

func storeID(w http.ResponseWriter, r *http.Request, h *Handler) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		httpjson.WriteErr(w, r, h.Logger, fmt.Errorf("%w: invalid id", errdefs.ErrInvalidArgument))
		return 0, false
	}
	return id, true
}

// GET /api/v1/secret-stores
func (h *Handler) listSecretStores(w http.ResponseWriter, r *http.Request) {
	list, err := h.SecretStores.List(r.Context())
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]any{"stores": list})
}

// POST /api/v1/secret-stores
func (h *Handler) createSecretStore(w http.ResponseWriter, r *http.Request) {
	var in secretstores.Input
	if !httpjson.Decode(w, r, &in) {
		return
	}
	st, err := h.SecretStores.Create(r.Context(), in, principalName(r))
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusCreated, st)
}

// PUT /api/v1/secret-stores/{id}
func (h *Handler) updateSecretStore(w http.ResponseWriter, r *http.Request) {
	id, ok := storeID(w, r, h)
	if !ok {
		return
	}
	var in secretstores.Input
	if !httpjson.Decode(w, r, &in) {
		return
	}
	st, err := h.SecretStores.Update(r.Context(), id, in)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, st)
}

// DELETE /api/v1/secret-stores/{id}
func (h *Handler) deleteSecretStore(w http.ResponseWriter, r *http.Request) {
	id, ok := storeID(w, r, h)
	if !ok {
		return
	}
	if err := h.SecretStores.Delete(r.Context(), id); err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// POST /api/v1/secret-stores/{id}/check  {"reference"?}: signs in, and reads the secret of
// reference without returning it.
func (h *Handler) checkSecretStore(w http.ResponseWriter, r *http.Request) {
	id, ok := storeID(w, r, h)
	if !ok {
		return
	}
	var in struct {
		Reference string `json:"reference"`
	}
	if r.ContentLength != 0 && !httpjson.Decode(w, r, &in) {
		return
	}
	if err := h.SecretStores.Check(r.Context(), id, in.Reference); err != nil {
		httpjson.Write(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]any{"ok": true})
}
