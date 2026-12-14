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

// TestStacksGitBackup commits the configuration of the stacks of the local environment and an
// agent's to a repository, without secret values (#41, ADR-0075).
func TestStacksGitBackup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := &agent.Hub{Version: "0.4.0"}
	envs := environment.NewRegistry(environment.Local(deployRuntime{compose: &recordCompose{}}, "default"))
	schedules, vars := itemServices(ctx, t, envs)
	schedules.Jobs, schedules.AllowFileRepos = jobs.NewManager(), true
	srv := newTestServer(t, Config{
		Agents: hub, Environments: envs, Schedules: schedules, Variables: vars, Jobs: schedules.Jobs.(*jobs.Manager),
		Stacks:    &stacks.Service{Dir: t.TempDir()},
		GitStacks: &gitstacks.Service{Dir: t.TempDir(), Store: lastStoreFor(ctx, t), AllowFile: true},
	})
	_, admin, err := lastAuth.Login(ctx, "admin", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return apiCall(ctx, t, srv.URL, admin, method, path, body)
	}
	if code, out := call(http.MethodPost, "/api/v1/environments/local/stacks", map[string]any{
		"name": "web", "compose": "services:\n  web:\n    image: nginx\n", "env": "A=1\nSECRET_X=hunter2\n",
		"variables": []map[string]any{{"name": "PUBLIC", "value": "visible"}, {"name": "TOKEN", "value": "t0ps3cret", "secret": true}},
	}); code != http.StatusCreated {
		t.Fatalf("create stack = %d %v", code, out)
	}
	_, created := call(http.MethodPost, "/api/v1/environments", map[string]string{"id": "edge", "name": "Edge"})
	edgeStacks := t.TempDir()
	if err := os.MkdirAll(filepath.Join(edgeStacks, "api"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(edgeStacks, "api", "compose.yaml"), []byte("services: {api: {image: x}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	startAgent(ctx, t, srv.URL, created["enrolment"].(map[string]any)["token"].(string), hub, func(c *Config) {
		c.Stacks = &stacks.Service{Dir: edgeStacks}
	})

	bare := filepath.Join(t.TempDir(), "config.git")
	if _, err := git.PlainInit(bare, true); err != nil {
		t.Fatal(err)
	}
	code, s := call(http.MethodPost, "/api/v1/schedules", map[string]any{"name": "to-git", "kind": "stacks.git-backup", "cron": "@daily", "enabled": false,
		"options": map[string]any{"repoUrl": "file://" + bare, "repoPath": "/nerdui/"}})
	if code != http.StatusCreated {
		t.Fatalf("schedule = %d %v", code, s)
	}
	if code, out := call(http.MethodPost, fmt.Sprintf("/api/v1/schedules/%v/run", s["id"]), nil); code != http.StatusAccepted {
		t.Fatalf("run = %d %v", code, out)
	}
	deadline := time.Now().Add(20 * time.Second)
	var runs map[string]any
	for {
		_, runs = call(http.MethodGet, fmt.Sprintf("/api/v1/schedules/%v/runs", s["id"]), nil)
		list, _ := runs["runs"].([]any)
		if len(list) > 0 && list[0].(map[string]any)["status"] != "running" {
			if st := list[0].(map[string]any)["status"]; st != "succeeded" {
				t.Fatalf("run = %v", list[0])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("run did not finish: %v", runs)
		}
		time.Sleep(50 * time.Millisecond)
	}

	check := filepath.Join(t.TempDir(), "check")
	if _, _, err := gitrepo.Clone(ctx, check, gitrepo.Options{URL: "file://" + bare, Ref: "main", AllowFile: true}); err != nil {
		t.Fatal(err)
	}
	read := func(p string) string {
		b, err := os.ReadFile(filepath.Join(check, p))
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		return string(b)
	}
	if !strings.Contains(read("nerdui/local/stacks/web/compose.yaml"), "image: nginx") {
		t.Error("local compose file")
	}
	meta := read("nerdui/local/stacks/web/stack.yaml")
	for _, want := range []string{"PUBLIC: visible", "- TOKEN", "- A", "- SECRET_X", "mode: managed"} {
		if !strings.Contains(meta, want) {
			t.Errorf("stack.yaml lacks %q:\n%s", want, meta)
		}
	}
	for _, secret := range []string{"t0ps3cret", "hunter2"} {
		if strings.Contains(meta, secret) {
			t.Errorf("stack.yaml leaks %q:\n%s", secret, meta)
		}
	}
	if !strings.Contains(read("nerdui/edge/stacks/api/compose.yaml"), "image: x") {
		t.Error("edge compose file")
	}
}
