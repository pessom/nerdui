// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/agent"
	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/secretbox"
	"github.com/pessom/nerdui/internal/secretstores"
)

// TestSecretStores manages a Vault store through the API and resolves references for an agent
// through its tunnel, limited to the environments the store allows (#36, ADR-0079).
func TestSecretStores(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	vault := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Vault-Token") != "root" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/v1/auth/token/lookup-self":
			_, _ = w.Write([]byte(`{"data":{}}`))
		case "/v1/secret/data/app":
			_, _ = w.Write([]byte(`{"data":{"data":{"password":"s3cret"}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer vault.Close()
	box, err := secretbox.LoadOrCreate(filepath.Join(t.TempDir(), secretbox.FileName))
	if err != nil {
		t.Fatal(err)
	}
	stores := &secretstores.Service{Store: lastStoreFor(ctx, t), Box: box}
	hub := &agent.Hub{Version: "0.4.0", ResolveSecrets: stores.ResolveRefs}
	srv := newTestServer(t, Config{Agents: hub, Environments: withRuntime(fakeRuntime{}).Environments, SecretStores: stores})
	_, admin, err := lastAuth.Login(ctx, "admin", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return apiCall(ctx, t, srv.URL, admin, method, path, body)
	}
	code, st := call(http.MethodPost, "/api/v1/secret-stores", map[string]any{
		"name": "vault", "kind": "vault", "settings": map[string]any{"address": vault.URL},
		"credentials": map[string]any{"token": "root"}, "environments": []string{"edge"},
	})
	if code != http.StatusCreated || st["hasCredentials"] != true || st["credentials"] != nil {
		t.Fatalf("create = %d %v", code, st)
	}
	id := fmt.Sprint(st["id"])
	if code, out := call(http.MethodPost, "/api/v1/secret-stores/"+id+"/check", map[string]any{"reference": "secret://vault/app#password"}); code != http.StatusOK || out["ok"] != true {
		t.Fatalf("check = %d %v", code, out)
	}
	if code, out := call(http.MethodPost, "/api/v1/secret-stores/"+id+"/check", nil); code != http.StatusOK || out["ok"] != true {
		t.Fatalf("check sign-in = %d %v", code, out)
	}
	if code, out := call(http.MethodGet, "/api/v1/secret-stores", nil); code != http.StatusOK || len(out["stores"].([]any)) != 1 {
		t.Fatalf("list = %d %v", code, out)
	}

	// An agent asks the server for the values; it never sees the store's credentials.
	_, created := call(http.MethodPost, "/api/v1/environments", map[string]string{"id": "edge", "name": "Edge"})
	outbox := &agent.Outbox{}
	startAgentWith(ctx, t, srv.URL, created["enrolment"].(map[string]any)["token"].(string), hub, nil, outbox)
	vars := map[string]string{"A": "plain", "PASSWORD": "secret://vault/app#password"}
	var got map[string]string
	deadline := time.Now().Add(5 * time.Second)
	for {
		// The outbox learns the tunnel once the agent has connected.
		if got, err = outbox.ResolveSecrets(ctx, vars); err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil || got["PASSWORD"] != "s3cret" || got["A"] != "plain" {
		t.Fatalf("resolve on edge = %v, %v", got, err)
	}

	// The store is not for other environments.
	if _, err := stores.Resolve(ctx, "local", vars); !errdefs.IsPermissionDenied(err) {
		t.Fatalf("local: %v", err)
	}
	if code, _ := call(http.MethodPut, "/api/v1/secret-stores/"+id, map[string]any{"name": "vault", "settings": map[string]any{"address": vault.URL}, "environments": []string{"local"}}); code != http.StatusOK {
		t.Fatalf("update = %d", code)
	}
	if _, err := outbox.ResolveSecrets(ctx, vars); err == nil {
		t.Fatal("edge resolved a store of local only")
	}
	if got, err := stores.Resolve(ctx, "local", vars); err != nil || got["PASSWORD"] != "s3cret" {
		t.Fatalf("local after update = %v, %v", got, err)
	}
	if code, _ := call(http.MethodDelete, "/api/v1/secret-stores/"+id, nil); code != http.StatusNoContent {
		t.Fatalf("delete = %d", code)
	}
}
