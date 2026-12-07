// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/jobs"
	"github.com/pessom/nerdui/internal/runtime"
	"github.com/pessom/nerdui/internal/scans"
	"github.com/pessom/nerdui/internal/store"
)

// Scanning images (#48, ADR-0067): a job scans, the result is kept and exported; a failure
// is kept too.
func TestImageScans(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	rt := writable()
	rt.scanReport = runtime.ScanReport{
		Scanner: "trivy 0.76.2",
		Counts:  runtime.SeverityCounts{Critical: 1, High: 1, Fixable: 1},
		Findings: []runtime.Finding{
			{ID: "CVE-1", Severity: "CRITICAL", Package: "openssl", Installed: "3.0", Fixed: "3.1", Title: "=HYPERLINK(\"x\")", Target: "os"},
			{ID: "CVE-2", Severity: "HIGH", Package: "zlib", Installed: "1.2", Target: "os"},
		},
	}
	m := jobs.NewManager()
	t.Cleanup(m.Close)
	svc := &scans.Service{Store: st.Write(), Jobs: m, TmpDir: t.TempDir()}
	admin := func(*http.Request) (authz.Subject, bool) { return authz.Subject{Role: authz.RoleAdmin}, true }
	r := chi.NewRouter()
	r.Route("/api/v1", func(r chi.Router) {
		h := &Handler{Envs: environment.NewRegistry(environment.Local(rt, "default")), Jobs: m, Scans: svc}
		h.Routes(r, authz.NewGuard(authz.AdminOnly{}, admin, nil))
	})
	const base = "/api/v1/environments/local/images"

	rec := send(t, r, http.MethodPost, base+"/scan?namespace=default", `{"image":"nginx:1.27"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("scan: %d %s", rec.Code, rec.Body)
	}
	var started struct{ Job jobs.Job }
	_ = json.Unmarshal(rec.Body.Bytes(), &started)
	if j := waitDone(t, m, started.Job.ID); j.Status != jobs.StatusSucceeded {
		t.Fatalf("job %+v", j)
	}
	rt.scanErr = errors.New("the scanner failed (exit code 1)")
	rec = send(t, r, http.MethodPost, base+"/scan?namespace=default", `{"image":"broken:1"}`)
	_ = json.Unmarshal(rec.Body.Bytes(), &started)
	if j := waitDone(t, m, started.Job.ID); j.Status != jobs.StatusFailed {
		t.Fatalf("failed job %+v", j)
	}

	var list struct{ Scans []scans.Scan }
	_ = json.Unmarshal(send(t, r, http.MethodGet, base+"/scans?namespace=default", "").Body.Bytes(), &list)
	if len(list.Scans) != 2 || list.Scans[0].Status != "failed" || list.Scans[1].Counts.Critical != 1 || list.Scans[1].Findings != nil {
		t.Fatalf("list %+v", list.Scans)
	}
	ok := list.Scans[1]
	var one scans.Scan
	_ = json.Unmarshal(send(t, r, http.MethodGet, base+"/scans/"+jsonInt(ok.ID)+"?namespace=default", "").Body.Bytes(), &one)
	if len(one.Findings) != 2 || one.Digest != "sha256:nginx:1.27" {
		t.Fatalf("scan %+v", one)
	}
	csv := send(t, r, http.MethodGet, base+"/scans/"+jsonInt(ok.ID)+"/export?namespace=default&format=csv", "")
	if !strings.Contains(csv.Body.String(), "CRITICAL,CVE-1,openssl,3.0,3.1") || !strings.Contains(csv.Body.String(), `'=HYPERLINK`) {
		t.Fatalf("csv %s", csv.Body)
	}
	if rec := send(t, r, http.MethodGet, base+"/scans/"+jsonInt(ok.ID)+"?namespace=other", ""); rec.Code != http.StatusNotFound {
		t.Errorf("scan of another namespace: %d", rec.Code)
	}
	if rec := send(t, r, http.MethodPost, base+"/scan-all?namespace=default", ""); rec.Code != http.StatusAccepted {
		t.Errorf("scan all: %d %s", rec.Code, rec.Body)
	}
}
