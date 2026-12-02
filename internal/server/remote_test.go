// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pessom/nerdui/internal/agent"
	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/store/db"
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
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, r)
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
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	state, err := agent.Join(ctx, agent.JoinOptions{Server: srv.URL, Token: enrolment["token"].(string), DataDir: t.TempDir(), Version: "0.4.2"})
	if err != nil {
		t.Fatal(err)
	}
	local := environment.Local(fakeRuntime{}, "default")
	local.ID, local.Name = state.Environment, state.Name
	agentAPI := New(Config{Agent: true, Environments: environment.NewRegistry(local), Logger: logger})
	go func() { _ = agent.Run(ctx, state, "0.4.2", agentAPI, logger) }()
	deadline := time.Now().Add(10 * time.Second)
	for !hub.Status("edge").Online {
		if time.Now().After(deadline) {
			t.Fatal("agent did not connect")
		}
		time.Sleep(20 * time.Millisecond)
	}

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
