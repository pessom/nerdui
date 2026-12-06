// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/environment"
)

// The host shell is off unless the host allows it, and only host:exec opens it (#67).
func TestHostShellGuards(t *testing.T) {
	router := func(enabled bool, role string) http.Handler {
		sub := func(*http.Request) (authz.Subject, bool) { return authz.Subject{Role: role}, true }
		r := chi.NewRouter()
		r.Route("/api/v1", func(r chi.Router) {
			h := &Handler{Envs: environment.NewRegistry(environment.Local(writable(), "default")), HostShell: enabled}
			h.Routes(r, authz.NewGuard(authz.Roles{Lookup: builtinRoles{}}, sub, nil))
		})
		return r
	}
	const path = "/api/v1/environments/local/host/shell"
	if rec := send(t, router(false, authz.RoleAdmin), http.MethodGet, path, ""); rec.Code != http.StatusForbidden ||
		!strings.Contains(rec.Body.String(), "--enable-host-shell") {
		t.Errorf("off: %d %s", rec.Code, rec.Body)
	}
	if rec := send(t, router(true, authz.RoleEditor), http.MethodGet, path, ""); rec.Code != http.StatusForbidden {
		t.Errorf("editor: %d %s", rec.Code, rec.Body)
	}
	// Allowed: the request goes on to the WebSocket upgrade, which a plain GET does not do.
	if rec := send(t, router(true, authz.RoleAdmin), http.MethodGet, path, ""); rec.Code == http.StatusForbidden {
		t.Errorf("admin: %d %s", rec.Code, rec.Body)
	}
	rec := send(t, router(true, authz.RoleAdmin), http.MethodGet, "/api/v1/environments/local", "")
	if !strings.Contains(rec.Body.String(), `"hostShell":true`) {
		t.Errorf("features: %s", rec.Body)
	}
}
