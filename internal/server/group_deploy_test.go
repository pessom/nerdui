// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/agent"
	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/deploypolicy"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/runtime"
	"github.com/pessom/nerdui/internal/stacks"
)

// deployRuntime records compose operations; images and containers are empty.
type deployRuntime struct {
	fakeRuntime
	compose *recordCompose
}

func (d deployRuntime) Compose() runtime.Compose                 { return d.compose }
func (d deployRuntime) Images() runtime.Images                   { return emptyImages{} }
func (d deployRuntime) Containers() runtime.Containers           { return emptyContainers{} }
func (d deployRuntime) System() runtime.System                   { return d }
func (d deployRuntime) Events() runtime.EventSource              { return noEvents{} }
func (d deployRuntime) Close() error                             { return nil }
func (d deployRuntime) Registries() runtime.Registries           { return nil }
func (d deployRuntime) Volumes() runtime.Volumes                 { return nil }
func (d deployRuntime) Networks() runtime.Networks               { return nil }
func (d deployRuntime) RegistryBrowser() runtime.RegistryBrowser { return nil }

type emptyImages struct{ runtime.Images }

func (emptyImages) List(context.Context, string) ([]runtime.Image, error) { return nil, nil }

type emptyContainers struct{ runtime.Containers }

func (emptyContainers) List(context.Context, string) ([]runtime.Container, error) { return nil, nil }

type recordCompose struct {
	runtime.Compose
	mu  sync.Mutex
	ops []string
	// fail makes up fail with this error.
	fail string
	// privileged records, per run, whether the caller had containers:privileged (ADR-0078).
	privileged []bool
}

func (c *recordCompose) Validate(_ context.Context, _, _, _ string, compose, _ []byte) ([]string, error) {
	if strings.Contains(string(compose), "invalid") {
		return nil, fmt.Errorf("%w: services must be a mapping", errdefs.ErrInvalidArgument)
	}
	return []string{"web"}, nil
}

func (c *recordCompose) Services(context.Context, string, string, string, string) ([]string, error) {
	return []string{"web"}, nil
}

func (c *recordCompose) Run(ctx context.Context, ns, project, _, op string, _ runtime.ComposeOptions, out io.Writer) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ops = append(c.ops, ns+"/"+project+":"+op)
	c.privileged = append(c.privileged, deploypolicy.Privileged(ctx))
	if op == runtime.ComposeUp && c.fail != "" {
		return fmt.Errorf("%s", c.fail)
	}
	_, _ = fmt.Fprintf(out, "%s done\n", op)
	return nil
}

func (c *recordCompose) recorded() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.ops, " ")
}

// TestGroupDeploy deploys a stack to a group of the local environment and an agent's (#104,
// ADR-0070): files are written on each host, images pulled on all hosts first, then deployed.
func TestGroupDeploy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := &agent.Hub{Version: "0.4.0"}
	localCompose, edgeCompose := &recordCompose{}, &recordCompose{}
	localDir, edgeDir := t.TempDir(), t.TempDir()
	srv := newTestServer(t, Config{
		Agents:       hub,
		Environments: environment.NewRegistry(environment.Local(deployRuntime{compose: localCompose}, "default")),
		Stacks:       &stacks.Service{Dir: localDir},
	})
	_, admin, err := lastAuth.Login(ctx, "admin", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return apiCall(ctx, t, srv.URL, admin, method, path, body)
	}
	_, created := call(http.MethodPost, "/api/v1/environments", map[string]string{"id": "edge", "name": "Edge"})
	startAgent(ctx, t, srv.URL, created["enrolment"].(map[string]any)["token"].(string), hub, func(c *Config) {
		local := environment.Local(deployRuntime{compose: edgeCompose}, "default")
		local.ID, local.Name = "edge", "Edge"
		c.Environments = environment.NewRegistry(local)
		c.Stacks = &stacks.Service{Dir: edgeDir}
	})
	// The local host has the stack already, with an old compose file.
	if err := os.MkdirAll(filepath.Join(localDir, "web"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "web", "compose.yaml"), []byte("services: {old: {image: x}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, group := call(http.MethodPost, "/api/v1/environment-groups", map[string]any{"name": "All", "kind": "static", "environments": []string{"local", "edge"}})
	deploy := fmt.Sprintf("/api/v1/environment-groups/%v/deploy", group["id"])
	compose := "services:\n  web:\n    image: nginx\n"

	wait := func(id string) map[string]any {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			_, j := call(http.MethodGet, "/api/v1/jobs/"+id, nil)
			if j["status"] != "running" {
				return j
			}
			if time.Now().After(deadline) {
				t.Fatalf("job still running: %v", j)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	if code, _ := call(http.MethodPost, deploy, map[string]any{"stack": "Bad Name", "compose": compose}); code != http.StatusBadRequest {
		t.Fatalf("bad stack name = %d", code)
	}
	code, started := call(http.MethodPost, deploy, map[string]any{"stack": "web", "compose": compose, "env": "A=1\n", "prePull": true, "parallel": 2})
	if code != http.StatusAccepted {
		t.Fatalf("deploy = %d %v", code, started)
	}
	j := wait(started["job"].(map[string]any)["id"].(string))
	result, _ := j["result"].(map[string]any)
	if j["status"] != "succeeded" || result["local"] != "deployed" || result["edge"] != "deployed" {
		t.Fatalf("job = %v", j)
	}
	for name, dir := range map[string]string{"local": localDir, "edge": edgeDir} {
		got, err := os.ReadFile(filepath.Join(dir, "web", "compose.yaml"))
		if err != nil || string(got) != compose {
			t.Errorf("%s compose = %q, %v", name, got, err)
		}
		if env, _ := os.ReadFile(filepath.Join(dir, "web", ".env")); string(env) != "A=1\n" {
			t.Errorf("%s .env = %q", name, env)
		}
	}
	// Pre-pull on every host, then up (which pulls again and recreates moved tags).
	for name, c := range map[string]*recordCompose{"local": localCompose, "edge": edgeCompose} {
		if got := c.recorded(); got != "default/web:pull default/web:pull default/web:up" {
			t.Errorf("%s ops = %s", name, got)
		}
	}

	// A failing host fails the job but not the others; invalid content is not retried.
	edgeCompose.fail = "port is already allocated"
	_, started = call(http.MethodPost, deploy, map[string]any{"stack": "web", "compose": compose + "# v2\n"})
	j = wait(started["job"].(map[string]any)["id"].(string))
	result, _ = j["result"].(map[string]any)
	if j["status"] != "failed" || result["local"] != "deployed" || !strings.Contains(fmt.Sprint(result["edge"]), "port is already allocated") {
		t.Fatalf("partial failure job = %v", j)
	}
	_, started = call(http.MethodPost, deploy, map[string]any{"stack": "web", "compose": "invalid", "retries": 3})
	begin := time.Now()
	j = wait(started["job"].(map[string]any)["id"].(string))
	result, _ = j["result"].(map[string]any)
	if j["status"] != "failed" || !strings.Contains(fmt.Sprint(result["local"]), "mapping") || time.Since(begin) > 5*time.Second {
		t.Fatalf("invalid content job = %v after %s", j, time.Since(begin))
	}

	// An empty group is refused.
	_, empty := call(http.MethodPost, "/api/v1/environment-groups", map[string]any{"name": "None", "kind": "dynamic", "tags": []string{"nothing"}})
	if code, _ := call(http.MethodPost, fmt.Sprintf("/api/v1/environment-groups/%v/deploy", empty["id"]), map[string]any{"stack": "web", "compose": compose}); code != http.StatusConflict {
		t.Fatalf("empty group = %d", code)
	}
}
