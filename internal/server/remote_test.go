// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pessom/nerdui/internal/agent"
	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/gitstacks"
	"github.com/pessom/nerdui/internal/jobs"
	"github.com/pessom/nerdui/internal/scheduler"
	"github.com/pessom/nerdui/internal/secretbox"
	"github.com/pessom/nerdui/internal/store"
	"github.com/pessom/nerdui/internal/store/db"
	"github.com/pessom/nerdui/internal/variables"
	"github.com/pessom/nerdui/internal/webhooks"
)

// TestRemoteEnvironment adds an environment, enrols a nerdui agent for it and uses it through
// the server: requests are authorized by the server and answered by the agent (ADR-0062).
func TestRemoteEnvironment(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := &agent.Hub{Version: "0.4.0"}
	srv := newTestServer(t, Config{Agents: hub, Fingerprint: func() string { return "AB:CD" }})
	_, admin, err := lastAuth.Login(ctx, "admin", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	call := func(is auth.Issued, method, path string, body any) (int, map[string]any) {
		t.Helper()
		return apiCall(ctx, t, srv.URL, is, method, path, body)
	}

	if code, _ := call(admin, http.MethodPost, "/api/v1/environments", map[string]string{"id": "local", "name": "x"}); code != http.StatusBadRequest {
		t.Fatalf("create local = %d", code)
	}
	code, created := call(admin, http.MethodPost, "/api/v1/environments", map[string]string{"id": "edge", "name": "Edge host"})
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, created)
	}
	enrolment := created["enrolment"].(map[string]any)
	if enrolment["fingerprint"] != "AB:CD" || enrolment["token"] == "" {
		t.Fatalf("enrolment = %v", enrolment)
	}

	// Not enrolled yet: listed, and its status explains it.
	_, list := call(admin, http.MethodGet, "/api/v1/environments", nil)
	envs := list["environments"].([]any)
	if len(envs) != 2 || envs[1].(map[string]any)["kind"] != "agent" {
		t.Fatalf("environments = %v", envs)
	}
	_, st := call(admin, http.MethodGet, "/api/v1/environments/edge/", nil)
	if st["status"] != "unavailable" || !strings.Contains(st["error"].(string), "no agent") {
		t.Fatalf("status = %v", st)
	}
	if code, _ := call(admin, http.MethodGet, "/api/v1/environments/edge/namespaces", nil); code != http.StatusServiceUnavailable {
		t.Fatalf("offline namespaces = %d", code)
	}

	// The agent: nerdui in agent mode with its own runtime.
	startAgent(ctx, t, srv.URL, enrolment["token"].(string), hub, nil)

	code, ns := call(admin, http.MethodGet, "/api/v1/environments/edge/namespaces", nil)
	if code != http.StatusOK || ns["default"] != "default" {
		t.Fatalf("namespaces through the agent = %d %v", code, ns)
	}
	_, st = call(admin, http.MethodGet, "/api/v1/environments/edge/", nil)
	agentInfo := st["agent"].(map[string]any)
	if st["status"] != "connected" || st["name"] != "Edge host" || st["kind"] != "agent" ||
		agentInfo["online"] != true || agentInfo["version"] != "0.4.2" {
		t.Fatalf("status = %v", st)
	}

	// Metrics for Prometheus come from the agent, labeled with its environment (ADR-0063).
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/environments/edge/metrics", nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: admin.Token})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	metrics, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(metrics), `nerdui_images_size_bytes{environment="edge"} 0`) {
		t.Fatalf("remote metrics = %d %s", resp.StatusCode, metrics)
	}

	// The server authorizes before forwarding: a viewer cannot create a namespace there.
	hash, _ := auth.HashPassword(testPassword, auth.Argon2Params{Memory: 64, Time: 1, Threads: 1, SaltLen: 16, KeyLen: 32})
	if _, err := lastStore.Write().CreateUser(ctx, db.CreateUserParams{Username: "viewer", PasswordHash: hash, Role: "viewer", Now: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	_, viewer, err := lastAuth.Login(ctx, "viewer", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := call(viewer, http.MethodPost, "/api/v1/environments/edge/namespaces", map[string]string{"name": "x"}); code != http.StatusForbidden {
		t.Fatalf("viewer creates a namespace = %d", code)
	}
	if code, _ := call(viewer, http.MethodDelete, "/api/v1/environments/edge/", nil); code != http.StatusForbidden {
		t.Fatalf("viewer removes the environment = %d", code)
	}

	// A new token, then removal closes the tunnel.
	if code, en := call(admin, http.MethodPost, "/api/v1/environments/edge/enrolment", nil); code != http.StatusCreated || en["token"] == "" {
		t.Fatalf("new enrolment = %d %v", code, en)
	}
	if code, _ := call(admin, http.MethodDelete, "/api/v1/environments/edge/", nil); code != http.StatusNoContent {
		t.Fatalf("delete = %d", code)
	}
	if hub.Status("edge").Online {
		t.Fatal("tunnel still open after removal")
	}
	if code, _ := call(admin, http.MethodGet, "/api/v1/environments/edge/namespaces", nil); code != http.StatusNotFound {
		t.Fatalf("removed environment = %d", code)
	}
}

// apiCall sends a JSON request as a signed-in user and decodes the JSON answer.
func apiCall(ctx context.Context, t *testing.T, base string, is auth.Issued, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(ctx, method, base+path, r)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: is.Token})
	req.Header.Set(auth.CSRFHeader, is.CSRFToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// startAgent joins an agent with the token and runs it until ctx ends; setup completes its
// configuration (services with the agent's own database).
func startAgent(ctx context.Context, t *testing.T, server, token string, hub *agent.Hub, setup func(*Config)) {
	t.Helper()
	startAgentWith(ctx, t, server, token, hub, setup, nil)
}

// startAgentWith is startAgent with an outbox for the agent's reports and requests.
func startAgentWith(ctx context.Context, t *testing.T, server, token string, hub *agent.Hub, setup func(*Config), outbox *agent.Outbox) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	state, err := agent.Join(ctx, agent.JoinOptions{Server: server, Token: token, DataDir: t.TempDir(), Version: "0.4.2"})
	if err != nil {
		t.Fatal(err)
	}
	local := environment.Local(fakeRuntime{}, "default")
	local.ID, local.Name = state.Environment, state.Name
	cfg := Config{Agent: true, Environments: environment.NewRegistry(local), Logger: logger}
	if setup != nil {
		setup(&cfg)
	}
	agentAPI := New(cfg)
	go func() { _ = agent.Run(ctx, state, "0.4.2", agentAPI, outbox, logger) }()
	deadline := time.Now().Add(10 * time.Second)
	for !hub.Status(state.Environment).Online {
		if time.Now().After(deadline) {
			t.Fatal("agent did not connect")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// itemServices returns schedules and variables kept in a database of their own.
func itemServices(ctx context.Context, t *testing.T, envs *environment.Registry) (*scheduler.Service, *variables.Service) {
	t.Helper()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	box, err := secretbox.LoadOrCreate(filepath.Join(t.TempDir(), secretbox.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return &scheduler.Service{Store: st.Write(), Environments: envs}, &variables.Service{Store: st.Write(), Box: box}
}

// TestRemoteItems: schedules and variables of a remote environment live on its agent; the
// server lists them with its own and forwards requests about them (ADR-0062).
func TestRemoteItems(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := &agent.Hub{Version: "0.4.0"}
	envs := withRuntime(fakeRuntime{}).Environments
	schedules, vars := itemServices(ctx, t, envs)
	srv := newTestServer(t, Config{Agents: hub, Environments: envs, Schedules: schedules, Variables: vars})
	_, admin, err := lastAuth.Login(ctx, "admin", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return apiCall(ctx, t, srv.URL, admin, method, path, body)
	}
	_, created := call(http.MethodPost, "/api/v1/environments", map[string]string{"id": "edge", "name": "Edge host"})
	token := created["enrolment"].(map[string]any)["token"].(string)
	startAgent(ctx, t, srv.URL, token, hub, func(cfg *Config) {
		cfg.Schedules, cfg.Variables = itemServices(ctx, t, cfg.Environments)
		cfg.GitStacks = &gitstacks.Service{Dir: t.TempDir(), Store: lastStoreFor(ctx, t)}
	})

	prune := func(name, env string) map[string]any {
		return map[string]any{"name": name, "kind": "prune", "environment": env, "namespace": "default",
			"cron": "0 3 * * *", "enabled": true, "options": map[string]any{"containers": true}}
	}
	if code, out := call(http.MethodPost, "/api/v1/schedules", prune("here", "local")); code != http.StatusCreated {
		t.Fatalf("local schedule = %d %v", code, out)
	}
	// The body's environment sends it to the agent, which knows "edge" as its own.
	code, remote := call(http.MethodPost, "/api/v1/schedules", prune("there", "edge"))
	if code != http.StatusCreated || remote["environment"] != "edge" {
		t.Fatalf("remote schedule = %d %v", code, remote)
	}
	_, list := call(http.MethodGet, "/api/v1/schedules", nil)
	items := list["schedules"].([]any)
	if len(items) != 2 || list["unavailable"] != nil {
		t.Fatalf("schedules = %v", list)
	}
	byEnv := map[string]string{}
	for _, it := range items {
		m := it.(map[string]any)
		byEnv[m["environment"].(string)] = m["name"].(string)
	}
	if byEnv["local"] != "here" || byEnv["edge"] != "there" {
		t.Fatalf("schedules by environment = %v", byEnv)
	}
	// Both have ID 1; the environment picks the right one.
	id := fmt.Sprint(remote["id"])
	if code, _ := call(http.MethodDelete, "/api/v1/schedules/"+id+"?environment=edge", nil); code != http.StatusNoContent {
		t.Fatalf("delete remote = %d", code)
	}
	_, list = call(http.MethodGet, "/api/v1/schedules", nil)
	if items := list["schedules"].([]any); len(items) != 1 || items[0].(map[string]any)["name"] != "here" {
		t.Fatalf("after delete = %v", list)
	}
	if code, _ := call(http.MethodGet, "/api/v1/schedules?environment=nowhere", nil); code != http.StatusNotFound {
		t.Fatalf("unknown environment = %d", code)
	}

	// Variables: each environment has its own.
	if code, out := call(http.MethodPut, "/api/v1/variables/TZ?environment=edge", map[string]any{"value": "UTC"}); code != http.StatusOK {
		t.Fatalf("put remote variable = %d %v", code, out)
	}
	_, remoteVars := call(http.MethodGet, "/api/v1/variables?environment=edge", nil)
	_, localVars := call(http.MethodGet, "/api/v1/variables", nil)
	if len(remoteVars["variables"].([]any)) != 1 || len(localVars["variables"].([]any)) != 0 {
		t.Fatalf("variables: remote %v, local %v", remoteVars, localVars)
	}

	// Git credentials are kept where the repositories are cloned.
	cred := map[string]any{"name": "ci", "kind": "token", "username": "bot", "secret": "s3cret"}
	if code, out := call(http.MethodPost, "/api/v1/git/credentials?environment=edge", cred); code != http.StatusCreated {
		t.Fatalf("remote credential = %d %v", code, out)
	}
	_, creds := call(http.MethodGet, "/api/v1/git/credentials?environment=edge", nil)
	if list := creds["credentials"].([]any); len(list) != 1 || list[0].(map[string]any)["secret"] != nil {
		t.Fatalf("remote credentials = %v", creds)
	}
	if code, _ := call(http.MethodGet, "/api/v1/git/credentials", nil); code != http.StatusNotImplemented {
		t.Fatalf("server credentials without Git stacks = %d", code)
	}

	// An offline agent is reported, not hidden.
	hub.Disconnect("edge")
	_, list = call(http.MethodGet, "/api/v1/schedules", nil)
	un, _ := list["unavailable"].([]any)
	if len(un) != 1 || un[0].(map[string]any)["environment"] != "edge" {
		t.Fatalf("offline agent = %v", list)
	}
}

// TestRemoteWebhooks: an agent's webhook tokens start with its environment ID, and the server
// forwards their calls to it (ADR-0062).
func TestRemoteWebhooks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := &agent.Hub{Version: "0.4.0"}
	envs := withRuntime(fakeRuntime{}).Environments
	srv := newTestServer(t, Config{Agents: hub, Environments: envs, Webhooks: &webhooks.Service{Store: lastStoreFor(ctx, t), Environments: envs}})
	_, admin, err := lastAuth.Login(ctx, "admin", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return apiCall(ctx, t, srv.URL, admin, method, path, body)
	}
	_, created := call(http.MethodPost, "/api/v1/environments", map[string]string{"id": "edge", "name": "Edge host"})
	token := created["enrolment"].(map[string]any)["token"].(string)
	startAgent(ctx, t, srv.URL, token, hub, func(cfg *Config) {
		cfg.Webhooks = &webhooks.Service{Store: lastStoreFor(ctx, t), Environments: cfg.Environments,
			Jobs: jobs.NewManager(), TokenPrefix: "edge."}
	})

	// The agent has no stacks: its answer and the error it records show it got the call.
	hook := map[string]any{"name": "web", "environment": "edge", "namespace": "default",
		"targetKind": "stack", "target": "shop", "action": "redeploy", "enabled": true}
	code, out := call(http.MethodPost, "/api/v1/webhooks", hook)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, out)
	}
	path := out["path"].(string)
	if !strings.HasPrefix(path, "/api/v1/hooks/edge.") {
		t.Fatalf("path = %q", path)
	}
	_, list := call(http.MethodGet, "/api/v1/webhooks", nil)
	_, local := call(http.MethodGet, "/api/v1/webhooks?environment=local", nil)
	if len(list["webhooks"].([]any)) != 1 || len(local["webhooks"].([]any)) != 0 {
		t.Fatalf("webhooks: all %v, local %v", list, local)
	}

	// The call is public: no session. The agent runs it.
	post := func(p string) int {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+p, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if code := post(path); code != http.StatusNotImplemented {
		t.Fatalf("call = %d", code)
	}
	_, remote := call(http.MethodGet, "/api/v1/webhooks?environment=edge", nil)
	if w := remote["webhooks"].([]any)[0].(map[string]any); !strings.Contains(fmt.Sprint(w["lastError"]), "stacks are not available") {
		t.Fatalf("remote webhook after the call = %v", w)
	}
	if code := post("/api/v1/hooks/mars.x"); code != http.StatusNotFound {
		t.Fatalf("unknown environment = %d", code)
	}
	if code := post(path + "x"); code != http.StatusNotFound {
		t.Fatalf("wrong token = %d", code)
	}
	hub.Disconnect("edge")
	if code := post(path); code != http.StatusServiceUnavailable {
		t.Fatalf("offline = %d", code)
	}
}

// lastStoreFor opens a database of its own for a service.
func lastStoreFor(ctx context.Context, t *testing.T) *db.Queries {
	t.Helper()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st.Write()
}

// TestServerWithoutLocal: a server that only manages agents lists their environments and
// answers for the missing local one (ADR-0062, --no-local-environment).
func TestServerWithoutLocal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := &agent.Hub{Version: "0.4.0"}
	srv := newTestServer(t, Config{Agents: hub, Environments: environment.NewRegistry()})
	_, admin, err := lastAuth.Login(ctx, "admin", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return apiCall(ctx, t, srv.URL, admin, method, path, body)
	}
	if _, list := call(http.MethodGet, "/api/v1/environments", nil); len(list["environments"].([]any)) != 0 {
		t.Fatalf("environments = %v", list)
	}
	if code, _ := call(http.MethodGet, "/api/v1/version", nil); code != http.StatusOK {
		t.Fatalf("version = %d", code)
	}
	if code, _ := call(http.MethodGet, "/api/v1/environments/local/containers", nil); code != http.StatusNotFound {
		t.Fatalf("local = %d", code)
	}
	_, created := call(http.MethodPost, "/api/v1/environments", map[string]string{"id": "edge", "name": "Edge host"})
	startAgent(ctx, t, srv.URL, created["enrolment"].(map[string]any)["token"].(string), hub, nil)
	if code, ns := call(http.MethodGet, "/api/v1/environments/edge/namespaces", nil); code != http.StatusOK || ns["default"] != "default" {
		t.Fatalf("namespaces through the agent = %d %v", code, ns)
	}
}
