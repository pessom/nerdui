// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/runtime"
)

type fakeFiles struct {
	gotDir, gotPath string
	uploaded        map[string]string
}

func (f *fakeFiles) List(_ context.Context, _, _, dir string) ([]runtime.VolumeEntry, bool, error) {
	f.gotDir = dir
	return []runtime.VolumeEntry{{Name: "etc", Type: "dir"}, {Name: "app.conf", Type: "file", Size: 3}}, false, nil
}

func (f *fakeFiles) Preview(_ context.Context, _, _, p string) (runtime.VolumeFile, error) {
	f.gotPath = p
	return runtime.VolumeFile{Size: 3, Content: "a=1"}, nil
}

func (f *fakeFiles) Download(_ context.Context, _, _, p string) (runtime.VolumeDownload, error) {
	f.gotPath = p
	return runtime.VolumeDownload{Name: "app.conf", Size: 3,
		Write: func(w io.Writer) error { _, err := io.WriteString(w, "a=1"); return err },
		Close: func() error { return nil }}, nil
}

func (f *fakeFiles) Upload(_ context.Context, _, _, dir, name string, r io.Reader) (int64, error) {
	b, err := io.ReadAll(r)
	f.uploaded[dir+"/"+name] = string(b)
	return int64(len(b)), err
}

// Files of a running container (#21, ADR-0064): the terminal's permission and switch.
func TestContainerFiles(t *testing.T) {
	files := &fakeFiles{uploaded: map[string]string{}}
	rt := writable()
	rt.files = files
	router := func(disabled bool, role string) http.Handler {
		sub := func(*http.Request) (authz.Subject, bool) { return authz.Subject{Role: role}, true }
		r := chi.NewRouter()
		r.Route("/api/v1", func(r chi.Router) {
			h := &Handler{Envs: environment.NewRegistry(environment.Local(rt, "default")), ExecDisabled: disabled}
			h.Routes(r, authz.NewGuard(authz.Roles{Lookup: builtinRoles{}}, sub, nil))
		})
		return r
	}
	r := router(false, authz.RoleAdmin)
	const base = "/api/v1/environments/local/containers/c1/files"

	rec := send(t, r, http.MethodGet, base+"?path=/etc", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"app.conf"`) || files.gotDir != "/etc" {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	if rec := send(t, r, http.MethodGet, base+"/preview?path=/app.conf", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "a=1") {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body)
	}
	rec = send(t, r, http.MethodGet, base+"/download?path=/app.conf", "")
	if rec.Code != http.StatusOK || rec.Body.String() != "a=1" || !strings.Contains(rec.Header().Get("Content-Disposition"), "app.conf") {
		t.Fatalf("download: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for name, content := range map[string]string{"a.txt": "A", "b.txt": "BB"} {
		fw, _ := mw.CreateFormFile("file", name)
		_, _ = io.WriteString(fw, content)
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, base+"/upload?path=/tmp", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	up := httptest.NewRecorder()
	r.ServeHTTP(up, req)
	if up.Code != http.StatusOK || files.uploaded["/tmp/a.txt"] != "A" || files.uploaded["/tmp/b.txt"] != "BB" {
		t.Fatalf("upload: %d %s %v", up.Code, up.Body, files.uploaded)
	}

	// A viewer cannot open a terminal, so neither the files.
	if rec := send(t, router(false, authz.RoleViewer), http.MethodGet, base, ""); rec.Code != http.StatusForbidden {
		t.Errorf("viewer: %d", rec.Code)
	}
	if rec := send(t, router(true, authz.RoleAdmin), http.MethodGet, base, ""); rec.Code != http.StatusForbidden ||
		!strings.Contains(rec.Body.String(), "--disable-exec") {
		t.Errorf("disabled: %d %s", rec.Code, rec.Body)
	}
}

// builtinRoles looks up the built-in roles' permissions.
type builtinRoles struct{}

func (builtinRoles) RolePermissions(_ context.Context, role string) ([]authz.Action, error) {
	perms, _ := authz.Builtin(role)
	return perms, nil
}
