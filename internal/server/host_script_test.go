// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pessom/nerdui/internal/agent"
	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/jobs"
	"github.com/pessom/nerdui/internal/store/db"
)

// TestHostScripts: scripts on the host need host:exec, on the server and through an agent,
// and a host that allows them (#105, ADR-0071). A client cannot claim host:exec with the
// agent's header.
func TestHostScripts(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := &agent.Hub{Version: "0.4.0"}
	envs := withRuntime(fakeRuntime{}).Environments
	schedules, _ := itemServices(ctx, t, envs)
	schedules.HostScripts = true
	ran := make(chan string, 10)
	fake := func(_ context.Context, script string, out io.Writer) (int, error) {
		ran <- script
		_, _ = fmt.Fprintln(out, "ran", script)
		return 0, nil
	}
	schedules.RunScript, schedules.Jobs = fake, jobs.NewManager()
	srv := newTestServer(t, Config{Agents: hub, Environments: envs, Schedules: schedules, Jobs: schedules.Jobs.(*jobs.Manager), HostShell: true, RunScript: fake})
	_, admin, err := lastAuth.Login(ctx, "admin", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	// An operator of settings without host:exec.
	if _, err := lastAuth.CreateRole(ctx, func(authz.Action) bool { return true }, "settings", "",
		[]authz.Action{authz.SettingsRead, authz.SettingsWrite, authz.SystemRead, authz.JobsRead}); err != nil {
		t.Fatal(err)
	}
	hash, _ := auth.HashPassword(testPassword, auth.Argon2Params{Memory: 64, Time: 1, Threads: 1, SaltLen: 16, KeyLen: 32})
	if _, err := lastStore.Write().CreateUser(ctx, db.CreateUserParams{Username: "ops", PasswordHash: hash, Role: "settings", Now: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	_, ops, err := lastAuth.Login(ctx, "ops", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	_, created := apiCall(ctx, t, srv.URL, admin, http.MethodPost, "/api/v1/environments", map[string]string{"id": "edge", "name": "Edge"})
	startAgent(ctx, t, srv.URL, created["enrolment"].(map[string]any)["token"].(string), hub, func(c *Config) {
		c.HostShell, c.RunScript = true, fake
		c.Schedules, _ = itemServices(ctx, t, c.Environments)
		c.Jobs = jobs.NewManager()
		c.Schedules.HostScripts, c.Schedules.RunScript, c.Schedules.Jobs = true, fake, c.Jobs
	})

	script := func(name, env string) map[string]any {
		return map[string]any{"name": name, "kind": "host.script", "environment": env, "target": "df -h", "cron": "@daily", "enabled": true}
	}
	for _, env := range []string{"local", "edge"} {
		// Without host:exec: refused, also when the client sends the agent's header.
		if code, out := callWith(ctx, t, srv.URL, ops, http.MethodPost, "/api/v1/schedules", script("s-"+env, env),
			map[string]string{agent.HeaderHostExec: "1"}); code != http.StatusForbidden {
			t.Fatalf("%s: schedule without host:exec = %d %v", env, code, out)
		}
		code, s := apiCall(ctx, t, srv.URL, admin, http.MethodPost, "/api/v1/schedules", script("s-"+env, env))
		if code != http.StatusCreated {
			t.Fatalf("%s: schedule = %d %v", env, code, s)
		}
		id := fmt.Sprint(s["id"])
		for _, req := range []struct{ method, path string }{
			{http.MethodPost, "/api/v1/schedules/" + id + "/run?environment=" + env},
			{http.MethodDelete, "/api/v1/schedules/" + id + "?environment=" + env},
		} {
			if code, out := apiCall(ctx, t, srv.URL, ops, req.method, req.path, nil); code != http.StatusForbidden {
				t.Fatalf("%s: %s %s by ops = %d %v", env, req.method, req.path, code, out)
			}
		}
		if code, out := apiCall(ctx, t, srv.URL, admin, http.MethodPost, "/api/v1/schedules/"+id+"/run?environment="+env, nil); code != http.StatusAccepted {
			t.Fatalf("%s: run = %d %v", env, code, out)
		}
		select {
		case got := <-ran:
			if got != "df -h" {
				t.Fatalf("%s ran %q", env, got)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: the script did not run", env)
		}

		// Once, as a job.
		path := "/api/v1/environments/" + env + "/host/script"
		if code, _ := apiCall(ctx, t, srv.URL, ops, http.MethodPost, path, map[string]any{"script": "uptime"}); code != http.StatusForbidden {
			t.Fatalf("%s: one-off by ops = %d", env, code)
		}
		if code, out := apiCall(ctx, t, srv.URL, admin, http.MethodPost, path, map[string]any{"script": "uptime"}); code != http.StatusAccepted {
			t.Fatalf("%s: one-off = %d %v", env, code, out)
		}
		if got := <-ran; got != "uptime" {
			t.Fatalf("%s one-off ran %q", env, got)
		}
	}

	// On a group: once, as one job showing each host's output, and as a schedule on each host.
	_, group := apiCall(ctx, t, srv.URL, admin, http.MethodPost, "/api/v1/environment-groups",
		map[string]any{"name": "All", "kind": "static", "environments": []string{"local", "edge"}})
	base := fmt.Sprintf("/api/v1/environment-groups/%v", group["id"])
	if code, _ := apiCall(ctx, t, srv.URL, ops, http.MethodPost, base+"/script", map[string]any{"script": "hostname"}); code != http.StatusForbidden {
		t.Fatalf("group script by ops = %d", code)
	}
	code, started := apiCall(ctx, t, srv.URL, admin, http.MethodPost, base+"/script", map[string]any{"script": "hostname"})
	if code != http.StatusAccepted {
		t.Fatalf("group script = %d %v", code, started)
	}
	j := waitJob(ctx, t, srv.URL, admin, started["job"].(map[string]any)["id"].(string))
	result, _ := j["result"].(map[string]any)
	if j["status"] != "succeeded" || result["local"] != "exit code 0" || result["edge"] != "exit code 0" {
		t.Fatalf("group script job = %v", j)
	}
	if out := jobOutput(t, schedules.Jobs.(*jobs.Manager), j["id"].(string)); !strings.Contains(out, "[edge]") || !strings.Contains(out, "ran hostname") {
		t.Fatalf("group script output = %q", out)
	}
	<-ran
	<-ran

	if code, _ := apiCall(ctx, t, srv.URL, ops, http.MethodPost, base+"/schedules", script("nightly", "")); code != http.StatusForbidden {
		t.Fatalf("group script schedule by ops = %d", code)
	}
	code, created2 := apiCall(ctx, t, srv.URL, admin, http.MethodPost, base+"/schedules", script("nightly", ""))
	results, _ := created2["results"].([]any)
	if code != http.StatusOK || len(results) != 2 {
		t.Fatalf("group schedules = %d %v", code, created2)
	}
	for _, r := range results {
		m := r.(map[string]any)
		if m["error"] != nil || m["schedule"].(map[string]any)["environment"] != m["environment"] {
			t.Fatalf("group schedule result = %v", m)
		}
	}
	// A name in use on a host fails there only.
	code, again := apiCall(ctx, t, srv.URL, admin, http.MethodPost, base+"/schedules", script("nightly", ""))
	results, _ = again["results"].([]any)
	if code != http.StatusOK || len(results) != 2 || !strings.Contains(fmt.Sprint(results[0].(map[string]any)["error"]), "exists") {
		t.Fatalf("duplicate group schedules = %d %v", code, again)
	}
}

func waitJob(ctx context.Context, t *testing.T, base string, is auth.Issued, id string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		_, j := apiCall(ctx, t, base, is, http.MethodGet, "/api/v1/jobs/"+id, nil)
		if j["status"] != "running" {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("job still running: %v", j)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func jobOutput(t *testing.T, m *jobs.Manager, id string) string {
	t.Helper()
	out, ok := m.Output(id)
	if !ok {
		t.Fatalf("job %s not found", id)
	}
	return out
}

// callWith is apiCall with extra request headers.
func callWith(ctx context.Context, t *testing.T, base string, is auth.Issued, method, path string, body any, headers map[string]string) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.CSRFHeader, is.CSRFToken)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: is.Token})
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}
