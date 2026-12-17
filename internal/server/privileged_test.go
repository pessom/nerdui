// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/pessom/nerdui/internal/agent"
	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/stacks"
	"github.com/pessom/nerdui/internal/store/db"
)

// TestPrivilegedGrant: deployments of callers with containers:privileged carry it into their
// jobs, group deploys and agents; other callers, webhooks and automatic work do not, and a
// client cannot claim it with the agent's header (#81, ADR-0078).
func TestPrivilegedGrant(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := &agent.Hub{Version: "0.4.0"}
	localCompose, edgeCompose := &recordCompose{}, &recordCompose{}
	srv := newTestServer(t, Config{
		Agents:       hub,
		Environments: environment.NewRegistry(environment.Local(deployRuntime{compose: localCompose}, "default")),
		Stacks:       &stacks.Service{Dir: t.TempDir()},
	})
	_, admin, err := lastAuth.Login(ctx, "admin", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	// A deployer: stacks, without containers:privileged.
	if _, err := lastAuth.CreateRole(ctx, func(authz.Action) bool { return true }, "deployer", "",
		[]authz.Action{authz.StacksRead, authz.StacksWrite, authz.StacksDeploy, authz.SystemRead, authz.JobsRead}); err != nil {
		t.Fatal(err)
	}
	hash, _ := auth.HashPassword(testPassword, auth.Argon2Params{Memory: 64, Time: 1, Threads: 1, SaltLen: 16, KeyLen: 32})
	if _, err := lastStore.Write().CreateUser(ctx, db.CreateUserParams{Username: "dev", PasswordHash: hash, Role: "deployer", Now: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	_, dev, err := lastAuth.Login(ctx, "dev", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	_, created := apiCall(ctx, t, srv.URL, admin, http.MethodPost, "/api/v1/environments", map[string]string{"id": "edge", "name": "Edge"})
	startAgent(ctx, t, srv.URL, created["enrolment"].(map[string]any)["token"].(string), hub, func(c *Config) {
		local := environment.Local(deployRuntime{compose: edgeCompose}, "default")
		local.ID, local.Name = "edge", "Edge"
		c.Environments = environment.NewRegistry(local)
		c.Stacks = &stacks.Service{Dir: t.TempDir()}
	})
	wait := func(is auth.Issued, id string) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			_, j := apiCall(ctx, t, srv.URL, is, http.MethodGet, "/api/v1/jobs/"+id, nil)
			if j["status"] != "running" {
				if j["status"] != "succeeded" {
					t.Fatalf("job = %v", j)
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("job still running: %v", j)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	last := func(c *recordCompose) bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.privileged[len(c.privileged)-1]
	}
	compose := "services:\n  web:\n    image: nginx\n"
	for _, env := range []string{"local", "edge"} {
		base := "/api/v1/environments/" + env + "/stacks"
		if code, out := apiCall(ctx, t, srv.URL, admin, http.MethodPost, base, map[string]any{"name": "web", "compose": compose}); code != http.StatusCreated {
			t.Fatalf("%s: create = %d %v", env, code, out)
		}
		c := map[string]*recordCompose{"local": localCompose, "edge": edgeCompose}[env]
		for _, tc := range []struct {
			who  string
			is   auth.Issued
			want bool
		}{{"admin", admin, true}, {"dev", dev, false}} {
			code, out := callWith(ctx, t, srv.URL, tc.is, http.MethodPost, base+"/web/up", nil,
				map[string]string{agent.HeaderPrivileged: "1"})
			if code != http.StatusAccepted {
				t.Fatalf("%s: up by %s = %d %v", env, tc.who, code, out)
			}
			wait(tc.is, out["job"].(map[string]any)["id"].(string))
			if got := last(c); got != tc.want {
				t.Errorf("%s: up by %s privileged = %v, want %v", env, tc.who, got, tc.want)
			}
		}
	}

	// A group deploy carries the caller's permission to every host.
	_, group := apiCall(ctx, t, srv.URL, admin, http.MethodPost, "/api/v1/environment-groups", map[string]any{"name": "All", "kind": "static", "environments": []string{"local", "edge"}})
	code, out := apiCall(ctx, t, srv.URL, admin, http.MethodPost, fmt.Sprintf("/api/v1/environment-groups/%v/deploy", group["id"]), map[string]any{"stack": "web", "compose": compose})
	if code != http.StatusAccepted {
		t.Fatalf("group deploy = %d %v", code, out)
	}
	wait(admin, out["job"].(map[string]any)["id"].(string))
	for name, c := range map[string]*recordCompose{"local": localCompose, "edge": edgeCompose} {
		c.mu.Lock()
		got := slices.Clone(c.privileged)
		c.mu.Unlock()
		if !got[len(got)-1] {
			t.Errorf("%s: group deploy privileged = %v", name, got)
		}
	}
}
