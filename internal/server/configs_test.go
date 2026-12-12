// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/pessom/nerdui/internal/agent"
	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/configs"
)

// TestConfigs keeps a config on the server and delivers it to a group of the local
// environment and an agent's (#106, ADR-0072).
func TestConfigs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := &agent.Hub{Version: "0.4.0"}
	localDir, edgeDir := t.TempDir(), t.TempDir()
	srv := newTestServer(t, Config{Agents: hub, ConfigsDir: localDir, Configs: &configs.Service{}})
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
		c.ConfigsDir = edgeDir
	})

	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	code, cfg := call(http.MethodPost, "/api/v1/configs", map[string]any{"name": "nginx", "files": []map[string]any{
		{"path": "conf.d/site.conf", "content": b64("server { listen 80; }")},
		{"path": "htpasswd", "content": b64("u:x"), "mode": 0o600},
	}})
	if code != http.StatusCreated || len(cfg["files"].([]any)) != 2 {
		t.Fatalf("create = %d %v", code, cfg)
	}
	if code, _ := call(http.MethodPost, "/api/v1/configs", map[string]any{"name": "bad", "files": []map[string]any{{"path": "../x"}}}); code != http.StatusBadRequest {
		t.Fatalf("bad path = %d", code)
	}
	code, detail := call(http.MethodGet, fmt.Sprintf("/api/v1/configs/%v", cfg["id"]), nil)
	if code != http.StatusOK || len(detail["content"].([]any)) != 2 {
		t.Fatalf("get = %d %v", code, detail)
	}

	_, group := call(http.MethodPost, "/api/v1/environment-groups", map[string]any{"name": "All", "kind": "static", "environments": []string{"local", "edge"}})
	code, started := call(http.MethodPost, fmt.Sprintf("/api/v1/configs/%v/deliver", cfg["id"]), map[string]any{"group": group["id"]})
	if code != http.StatusAccepted {
		t.Fatalf("deliver = %d %v", code, started)
	}
	j := waitJob(ctx, t, srv.URL, admin, started["job"].(map[string]any)["id"].(string))
	result, _ := j["result"].(map[string]any)
	if j["status"] != "succeeded" || result["local"] != filepath.Join(localDir, "nginx") || result["edge"] != filepath.Join(edgeDir, "nginx") {
		t.Fatalf("deliver job = %v", j)
	}
	for _, dir := range []string{localDir, edgeDir} {
		b, err := os.ReadFile(filepath.Join(dir, "nginx", "conf.d", "site.conf"))
		if err != nil || string(b) != "server { listen 80; }" {
			t.Fatalf("%s: site.conf = %q, %v", dir, b, err)
		}
		if fi, _ := os.Stat(filepath.Join(dir, "nginx", "htpasswd")); fi == nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s: htpasswd = %v", dir, fi)
		}
	}
	_, list := call(http.MethodGet, "/api/v1/environments/edge/configs", nil)
	if items := list["configs"].([]any); len(items) != 1 || items[0].(map[string]any)["name"] != "nginx" {
		t.Fatalf("edge configs = %v", list)
	}
	if code, _ := call(http.MethodDelete, "/api/v1/environments/edge/configs/nginx", nil); code != http.StatusNoContent {
		t.Fatalf("remove from edge = %d", code)
	}
	if _, err := os.Stat(filepath.Join(edgeDir, "nginx")); !os.IsNotExist(err) {
		t.Fatalf("edge config kept: %v", err)
	}
}
