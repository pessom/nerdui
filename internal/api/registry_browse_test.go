// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/runtime"
)

type fakeBrowser struct{ calls []string }

func (f *fakeBrowser) Search(_ context.Context, reg, q string) ([]runtime.RepoInfo, error) {
	f.calls = append(f.calls, "search "+reg+" "+q)
	return []runtime.RepoInfo{{Name: "app"}}, nil
}

func (f *fakeBrowser) Tags(_ context.Context, reg, repo string) ([]runtime.TagInfo, error) {
	f.calls = append(f.calls, "tags "+reg+" "+repo)
	return []runtime.TagInfo{{Name: "v1"}}, nil
}

func (f *fakeBrowser) Tag(_ context.Context, reg, repo, tag string) (runtime.TagDetail, error) {
	f.calls = append(f.calls, "tag "+reg+" "+repo+":"+tag)
	return runtime.TagDetail{Name: tag, Digest: "sha256:x"}, nil
}

func (f *fakeBrowser) DeleteTag(_ context.Context, reg, repo, tag string) (string, error) {
	f.calls = append(f.calls, "delete "+reg+" "+repo+":"+tag)
	return "sha256:x", nil
}

func (f *fakeBrowser) Retag(_ context.Context, reg, repo, tag, newTag string) error {
	f.calls = append(f.calls, "retag "+reg+" "+repo+":"+tag+" "+newTag)
	return nil
}

// Browsing registries (#50, #94): reads for registries:read, changes for registries:write.
func TestRegistryBrowse(t *testing.T) {
	browser := &fakeBrowser{}
	rt := writable()
	rt.browser = browser
	router := func(role string) http.Handler {
		sub := func(*http.Request) (authz.Subject, bool) { return authz.Subject{Role: role}, true }
		r := chi.NewRouter()
		r.Route("/api/v1", func(r chi.Router) {
			h := &Handler{Envs: environment.NewRegistry(environment.Local(rt, "default"))}
			h.Routes(r, authz.NewGuard(authz.Roles{Lookup: builtinRoles{}}, sub, nil))
		})
		return r
	}
	const base = "/api/v1/environments/local/registries/browse"
	viewer, admin := router(authz.RoleViewer), router(authz.RoleAdmin)
	for _, p := range []string{"/search?registry=r:5000&q=ap", "/tags?registry=r:5000&repository=app", "/tag?registry=r:5000&repository=app&tag=v1"} {
		if rec := send(t, viewer, http.MethodGet, base+p, ""); rec.Code != http.StatusOK {
			t.Errorf("viewer GET %s: %d %s", p, rec.Code, rec.Body)
		}
	}
	if rec := send(t, viewer, http.MethodDelete, base+"/tag?registry=r:5000&repository=app&tag=v1", ""); rec.Code != http.StatusForbidden {
		t.Errorf("viewer delete: %d", rec.Code)
	}
	if rec := send(t, admin, http.MethodDelete, base+"/tag?registry=r:5000&repository=app&tag=v1", ""); rec.Code != http.StatusOK {
		t.Errorf("admin delete: %d %s", rec.Code, rec.Body)
	}
	if rec := send(t, admin, http.MethodPost, base+"/retag", `{"registry":"r:5000","repository":"app","tag":"v1","newTag":"v2"}`); rec.Code != http.StatusNoContent {
		t.Errorf("retag: %d %s", rec.Code, rec.Body)
	}
	want := "search r:5000 ap|tags r:5000 app|tag r:5000 app:v1|delete r:5000 app:v1|retag r:5000 app:v1 v2"
	if got := strings.Join(browser.calls, "|"); got != want {
		t.Errorf("calls\n got %s\nwant %s", got, want)
	}
}
