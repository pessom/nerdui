// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"

	"github.com/pessom/nerdui/internal/agent"
	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/gitrepo"
	"github.com/pessom/nerdui/internal/gitstacks"
	"github.com/pessom/nerdui/internal/jobs"
	"github.com/pessom/nerdui/internal/stacks"
)

// TestGitOps compares a stacks repository with the local environment and an agent's and
// applies it (#40, ADR-0076).
func TestGitOps(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := &agent.Hub{Version: "0.4.0"}
	localCompose := &recordCompose{}
	envs := environment.NewRegistry(environment.Local(deployRuntime{compose: localCompose}, "default"))
	schedules, vars := itemServices(ctx, t, envs)
	localStacks, edgeStacks := t.TempDir(), t.TempDir()
	srv := newTestServer(t, Config{
		Agents: hub, Environments: envs, Schedules: schedules, Variables: vars, Jobs: jobs.NewManager(),
		Stacks:    &stacks.Service{Dir: localStacks},
		GitStacks: &gitstacks.Service{Dir: t.TempDir(), Store: lastStoreFor(ctx, t), AllowFile: true},
		Settings:  lastStoreFor(ctx, t),
	})
	_, admin, err := lastAuth.Login(ctx, "admin", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return apiCall(ctx, t, srv.URL, admin, method, path, body)
	}
	for _, name := range []string{"keep", "extra"} {
		if code, out := call(http.MethodPost, "/api/v1/environments/local/stacks", map[string]any{"name": name, "compose": "services:\n  " + name + ":\n    image: v1\n"}); code != http.StatusCreated {
			t.Fatalf("create %s = %d %v", name, code, out)
		}
	}
	_, created := call(http.MethodPost, "/api/v1/environments", map[string]string{"id": "edge", "name": "Edge"})
	startAgent(ctx, t, srv.URL, created["enrolment"].(map[string]any)["token"].(string), hub, func(c *Config) {
		local := environment.Local(deployRuntime{compose: &recordCompose{}}, "default")
		local.ID, local.Name = "edge", "Edge"
		c.Environments = environment.NewRegistry(local)
		c.Stacks = &stacks.Service{Dir: edgeStacks}
	})

	bare := filepath.Join(t.TempDir(), "stacks.git")
	if _, err := git.PlainInit(bare, true); err != nil {
		t.Fatal(err)
	}
	repo := gitrepo.Options{URL: "file://" + bare, AllowFile: true}
	publish := func(files map[string]string) string {
		t.Helper()
		b := map[string][]byte{}
		for k, v := range files {
			b[k] = []byte(v)
		}
		c, _, err := gitrepo.Publish(ctx, filepath.Join(t.TempDir(), "w"), repo, gitrepo.Publication{
			Branch: "main", Dirs: []string{"ops"}, Files: b, Message: "stacks", Name: "ops", Email: "ops@example", Now: time.Now(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return c.Hash
	}
	commit := publish(map[string]string{
		"ops/local/stacks/web/compose.yaml":  "services:\n  web:\n    image: nginx\n",
		"ops/local/stacks/keep/compose.yaml": "services:\n  keep:\n    image: v2\n",
		"ops/local/stacks/keep/stack.yaml":   "mode: managed\nvariables:\n  PUBLIC: from-git\nsecrets: [TOKEN]\n",
		"ops/edge/stacks/api/compose.yaml":   "services:\n  api:\n    image: x\n",
		"ops/nowhere/stacks/x/compose.yaml":  "services: {}\n",
	})

	if code, out := call(http.MethodPut, "/api/v1/gitops", map[string]any{"repoUrl": "file://" + bare, "path": "ops"}); code != http.StatusOK {
		t.Fatalf("settings = %d %v", code, out)
	}
	code, plan := call(http.MethodPost, "/api/v1/gitops/check", nil)
	if code != http.StatusOK || plan["commit"].(map[string]any)["hash"] != commit {
		t.Fatalf("check = %d %v", code, plan)
	}
	actions := map[string]string{}
	for _, c := range plan["changes"].([]any) {
		m := c.(map[string]any)
		actions[fmt.Sprint(m["environment"], "/", m["stack"])] = m["action"].(string)
	}
	want := map[string]string{"local/web": "create", "local/keep": "update", "local/extra": "extra", "edge/api": "create"}
	if fmt.Sprint(actions) != fmt.Sprint(want) || fmt.Sprint(plan["unknown"]) != "[nowhere]" {
		t.Fatalf("plan = %v (unknown %v)", actions, plan["unknown"])
	}

	// A commit pushed after the check is not applied blindly.
	if code, _ := call(http.MethodPost, "/api/v1/gitops/apply", map[string]any{"commit": "0000000"}); code != http.StatusConflict {
		t.Fatalf("stale commit = %d", code)
	}
	code, started := call(http.MethodPost, "/api/v1/gitops/apply", map[string]any{"commit": commit, "removeExtra": true})
	if code != http.StatusAccepted {
		t.Fatalf("apply = %d %v", code, started)
	}
	j := waitJob(ctx, t, srv.URL, admin, started["job"].(map[string]any)["id"].(string))
	if j["status"] != "succeeded" {
		t.Fatalf("apply job = %v", j)
	}
	read := func(dir, p string) string { b, _ := os.ReadFile(filepath.Join(dir, p)); return string(b) }
	if !strings.Contains(read(localStacks, "web/compose.yaml"), "nginx") || !strings.Contains(read(localStacks, "keep/compose.yaml"), "v2") ||
		!strings.Contains(read(edgeStacks, "api/compose.yaml"), "image: x") {
		t.Fatal("files not applied")
	}
	if _, err := os.Stat(filepath.Join(localStacks, "extra")); !os.IsNotExist(err) {
		t.Fatalf("extra stack kept: %v", err)
	}
	_, v := call(http.MethodGet, "/api/v1/environments/local/stacks/keep/variables", nil)
	if !strings.Contains(fmt.Sprint(v["variables"]), "from-git") {
		t.Fatalf("variables = %v", v)
	}
	// Deploying: a new stack is deployed in the default namespace; a changed one that is down
	// stays down.
	commit = publish(map[string]string{
		"ops/local/stacks/fresh/compose.yaml": "services:\n  fresh:\n    image: y\n",
		"ops/local/stacks/web/compose.yaml":   "services:\n  web:\n    image: nginx:2\n",
		"ops/local/stacks/keep/compose.yaml":  "services:\n  keep:\n    image: v2\n",
		"ops/local/stacks/keep/stack.yaml":    "mode: managed\nvariables:\n  PUBLIC: from-git\nsecrets: [TOKEN]\n",
		"ops/edge/stacks/api/compose.yaml":    "services:\n  api:\n    image: x\n",
	})
	call(http.MethodPost, "/api/v1/gitops/check", nil)
	_, started = call(http.MethodPost, "/api/v1/gitops/apply", map[string]any{"commit": commit, "deploy": true})
	if j := waitJob(ctx, t, srv.URL, admin, started["job"].(map[string]any)["id"].(string)); j["status"] != "succeeded" {
		t.Fatalf("deploy job = %v", j)
	}
	if got := localCompose.recorded(); !strings.Contains(got, "default/fresh:up") || strings.Contains(got, "web:up") {
		t.Fatalf("compose ops = %s", got)
	}

	// Now only the missing secret is left.
	_, plan = call(http.MethodPost, "/api/v1/gitops/check", nil)
	changes := plan["changes"].([]any)
	if len(changes) != 1 || !strings.Contains(fmt.Sprint(changes[0]), "TOKEN") {
		t.Fatalf("after apply = %v", changes)
	}
}
