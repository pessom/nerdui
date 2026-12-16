// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/pessom/nerdui/internal/agent"
	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/deploypolicy"
	"github.com/pessom/nerdui/internal/imagepolicy"
	"github.com/pessom/nerdui/internal/privileged"
	"github.com/pessom/nerdui/internal/runtime"
)

// TestDeployPolicy sets the images allowed globally and per environment, and checks that the
// server hands an agent the policy of its environment when it connects and when it changes
// (#95, ADR-0077).
func TestDeployPolicy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := &agent.Hub{Version: "0.4.0"}
	policies := &deploypolicy.Service{Store: lastStoreFor(ctx, t)}
	srv := newTestServer(t, Config{Agents: hub, Environments: withRuntime(fakeRuntime{}).Environments, Policies: policies})
	_, admin, err := lastAuth.Login(ctx, "admin", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return apiCall(ctx, t, srv.URL, admin, method, path, body)
	}

	if code, out := call(http.MethodPut, "/api/v1/deploy-policy", map[string]any{"allowedImages": []string{"nginx", "ghcr.io/acme"}}); code != http.StatusOK ||
		!slices.Equal(stringList(out["allowedImages"]), []string{"docker.io/library/nginx", "ghcr.io/acme"}) {
		t.Fatalf("put global = %d %v", code, out)
	}
	if code, _ := call(http.MethodPut, "/api/v1/deploy-policy", map[string]any{"allowedImages": []string{"nginx:latest"}}); code != http.StatusBadRequest {
		t.Fatalf("a tag = %d", code)
	}

	// An agent gets the global policy when it connects.
	_, created := call(http.MethodPost, "/api/v1/environments", map[string]string{"id": "edge", "name": "Edge"})
	edge := &deploypolicy.Service{Store: lastStoreFor(ctx, t), Agent: true}
	startAgent(ctx, t, srv.URL, created["enrolment"].(map[string]any)["token"].(string), hub, func(c *Config) {
		c.Policies = edge
	})
	waitPolicy := func(want []string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			e, err := edge.Effective(ctx, "edge")
			if err == nil && slices.Equal(e.AllowedImages, want) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("agent policy = %+v, %v; want %v", e, err, want)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitPolicy([]string{"docker.io/library/nginx", "ghcr.io/acme"})

	// An override replaces it; the agent checks its images with it.
	if code, out := call(http.MethodPut, "/api/v1/deploy-policy/environments/edge", map[string]any{"allowedImages": []string{"alpine"}}); code != http.StatusOK {
		t.Fatalf("put edge = %d %v", code, out)
	}
	waitPolicy([]string{"docker.io/library/alpine"})
	guard := edge.Guard(func() string { return "edge" }, privileged.Checker{})
	if err := guard(ctx, runtime.Deployment{Images: []string{"nginx"}}); !errors.Is(err, imagepolicy.ErrDenied) {
		t.Fatalf("nginx on edge: %v", err)
	}
	if code, out := call(http.MethodGet, "/api/v1/deploy-policy/environments/edge", nil); code != http.StatusOK || out["overridden"] != true {
		t.Fatalf("get edge = %d %v", code, out)
	}
	if code, out := call(http.MethodGet, "/api/v1/deploy-policy", nil); code != http.StatusOK || len(out["environments"].([]any)) != 1 {
		t.Fatalf("get = %d %v", code, out)
	}
	if code, _ := call(http.MethodPut, "/api/v1/deploy-policy/environments/nope", map[string]any{"allowedImages": []string{}}); code != http.StatusNotFound {
		t.Fatalf("unknown environment = %d", code)
	}

	// Without the override, the global policy applies again, changes included.
	if code, _ := call(http.MethodDelete, "/api/v1/deploy-policy/environments/edge", nil); code != http.StatusNoContent {
		t.Fatalf("delete = %d", code)
	}
	waitPolicy([]string{"docker.io/library/nginx", "ghcr.io/acme"})
	call(http.MethodPut, "/api/v1/deploy-policy", map[string]any{"allowedImages": []string{}})
	waitPolicy([]string{})

	// The local environment is checked on the server.
	if code, out := call(http.MethodGet, "/api/v1/deploy-policy/environments/local", nil); code != http.StatusOK || out["overridden"] != false {
		t.Fatalf("get local = %d %v", code, out)
	}
}

func stringList(v any) []string {
	var out []string
	for _, s := range v.([]any) {
		out = append(out, s.(string))
	}
	return out
}
