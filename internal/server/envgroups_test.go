// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/pessom/nerdui/internal/agent"
	"github.com/pessom/nerdui/internal/auth"
)

// TestEnvironmentGroups tags environments and groups them statically and by tags (#103,
// ADR-0069).
func TestEnvironmentGroups(t *testing.T) {
	ctx := context.Background()
	srv := newTestServer(t, Config{Agents: &agent.Hub{Version: "0.4.0"}})
	_, admin, err := lastAuth.Login(ctx, "admin", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		return apiCall(ctx, t, srv.URL, admin, method, path, body)
	}
	for _, id := range []string{"edge-1", "edge-2"} {
		if code, _ := call(http.MethodPost, "/api/v1/environments", map[string]string{"id": id, "name": id}); code != http.StatusCreated {
			t.Fatalf("create %s = %d", id, code)
		}
	}
	if code, out := call(http.MethodPut, "/api/v1/environments/local/tags", map[string]any{"tags": []string{"Prod", "eu"}}); code != http.StatusOK ||
		fmt.Sprint(out["tags"]) != "[eu prod]" {
		t.Fatalf("tag local = %d %v", code, out)
	}
	if code, _ := call(http.MethodPut, "/api/v1/environments/edge-1/tags", map[string]any{"tags": []string{"prod"}}); code != http.StatusOK {
		t.Fatalf("tag edge-1 = %d", code)
	}
	if code, _ := call(http.MethodPut, "/api/v1/environments/edge-2/tags", map[string]any{"tags": []string{"bad tag"}}); code != http.StatusBadRequest {
		t.Fatalf("bad tag = %d", code)
	}
	if code, _ := call(http.MethodPut, "/api/v1/environments/nope/tags", map[string]any{"tags": []string{"x"}}); code != http.StatusNotFound {
		t.Fatalf("tag unknown environment = %d", code)
	}
	_, list := call(http.MethodGet, "/api/v1/environments", nil)
	if got := fmt.Sprint(list["environments"].([]any)[1].(map[string]any)["tags"]); got != "[prod]" {
		t.Fatalf("listed tags of edge-1 = %s", got)
	}
	if _, st := call(http.MethodGet, "/api/v1/environments/local/", nil); fmt.Sprint(st["tags"]) != "[eu prod]" {
		t.Fatalf("status tags = %v", st["tags"])
	}

	code, dyn := call(http.MethodPost, "/api/v1/environment-groups", map[string]any{"name": "Production", "kind": "dynamic", "tags": []string{"prod"}})
	if code != http.StatusCreated || fmt.Sprint(dyn["members"]) != "[local edge-1]" || dyn["createdBy"] != "admin" {
		t.Fatalf("dynamic group = %d %v", code, dyn)
	}
	code, static := call(http.MethodPost, "/api/v1/environment-groups", map[string]any{"name": "Edge", "kind": "static", "environments": []string{"edge-2", "edge-1"}})
	if code != http.StatusCreated || fmt.Sprint(static["members"]) != "[edge-1 edge-2]" {
		t.Fatalf("static group = %d %v", code, static)
	}
	if code, _ := call(http.MethodPost, "/api/v1/environment-groups", map[string]any{"name": "x", "kind": "static", "environments": []string{"nope"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown member = %d", code)
	}
	if code, _ := call(http.MethodPost, "/api/v1/environment-groups", map[string]any{"name": "edge", "kind": "static"}); code != http.StatusConflict {
		t.Fatalf("duplicate name = %d", code)
	}
	path := fmt.Sprintf("/api/v1/environment-groups/%v", dyn["id"])
	if code, out := call(http.MethodPut, path, map[string]any{"name": "Production EU", "kind": "dynamic", "tags": []string{"prod", "eu"}, "matchAll": true}); code != http.StatusOK ||
		fmt.Sprint(out["members"]) != "[local]" {
		t.Fatalf("update = %d %v", code, out)
	}

	// A removed environment leaves its groups.
	if code, _ := call(http.MethodDelete, "/api/v1/environments/edge-1/", nil); code != http.StatusNoContent {
		t.Fatalf("remove edge-1 = %d", code)
	}
	_, got := call(http.MethodGet, fmt.Sprintf("/api/v1/environment-groups/%v", static["id"]), nil)
	if fmt.Sprint(got["environments"]) != "[edge-2]" || fmt.Sprint(got["members"]) != "[edge-2]" {
		t.Fatalf("after removal = %v", got)
	}
	if code, _ := call(http.MethodDelete, path, nil); code != http.StatusNoContent {
		t.Fatalf("delete = %d", code)
	}
	if code, _ := call(http.MethodGet, path, nil); code != http.StatusNotFound {
		t.Fatalf("deleted group = %d", code)
	}
	_, groups := call(http.MethodGet, "/api/v1/environment-groups", nil)
	if n := len(groups["groups"].([]any)); n != 1 {
		t.Fatalf("groups = %v", groups)
	}
}
