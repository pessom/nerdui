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
	"github.com/pessom/nerdui/internal/hostmetrics"
	"github.com/pessom/nerdui/internal/jobs"
	"github.com/pessom/nerdui/internal/runtime"
)

// The metrics of an environment and of nerdui, in the Prometheus text format (#68, ADR-0063).
func TestMetricsExport(t *testing.T) {
	rt := writable()
	rt.summary = runtime.Summary{
		ImagesSize: 2048,
		Namespaces: []runtime.NamespaceSummary{
			{Name: "default", Containers: runtime.ContainerCounts{Total: 3, Running: 2, Stopped: 1, Unhealthy: 1}, Images: 4, Volumes: 2, Networks: 1},
			{Name: `we"ird`, Images: 1},
		},
	}
	proc := t.TempDir()
	sampler := &hostmetrics.Sampler{Proc: proc}
	writeProc(t, proc, "cpu 100 0 0 100 0 0 0 0\n")
	sampler.Collect(context.Background())
	writeProc(t, proc, "cpu 175 0 0 125 0 0 0 0\n")
	sampler.Collect(context.Background())
	m := jobs.NewManager()
	j, _ := m.Start(jobs.Spec{Kind: "x", Title: "x"}, func(context.Context, *jobs.Output) error { return nil })
	waitDone(t, m, j.ID)

	admin := func(*http.Request) (authz.Subject, bool) { return authz.Subject{Role: authz.RoleAdmin}, true }
	r := chi.NewRouter()
	r.Route("/api/v1", func(r chi.Router) {
		h := &Handler{Envs: environment.NewRegistry(environment.Local(rt, "default")), Jobs: m, HostMetrics: sampler}
		h.Routes(r, authz.NewGuard(authz.AdminOnly{}, admin, nil))
	})

	rec := send(t, r, http.MethodGet, "/api/v1/environments/local/metrics", "")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain; version=0.0.4") {
		t.Fatalf("environment metrics: %d %s %s", rec.Code, rec.Header().Get("Content-Type"), body)
	}
	for _, want := range []string{
		"# TYPE nerdui_containers gauge\n",
		`nerdui_containers{environment="local",namespace="default",state="running"} 2` + "\n",
		`nerdui_containers{environment="local",namespace="default",state="stopped"} 1` + "\n",
		`nerdui_containers_unhealthy{environment="local",namespace="default"} 1` + "\n",
		`nerdui_images{environment="local",namespace="we\"ird"} 1` + "\n",
		`nerdui_images_size_bytes{environment="local"} 2048` + "\n",
		`nerdui_host_cpu_percent{environment="local"} 75` + "\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in\n%s", want, body)
		}
	}
	if n := strings.Count(body, "# TYPE nerdui_containers gauge"); n != 1 {
		t.Errorf("TYPE of nerdui_containers written %d times", n)
	}

	rec = send(t, r, http.MethodGet, "/api/v1/metrics", "")
	body = rec.Body.String()
	for _, want := range []string{
		`nerdui_build_info{version="`,
		`nerdui_jobs{status="succeeded"} 1` + "\n",
		`nerdui_jobs{status="running"} 0` + "\n",
		`nerdui_environments{kind="local",status="online"} 1` + "\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in\n%s", want, body)
		}
	}
}
