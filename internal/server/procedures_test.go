// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/cli"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/jobs"
	"github.com/pessom/nerdui/internal/procedures"
	"github.com/pessom/nerdui/internal/stacks"
	"github.com/pessom/nerdui/internal/store/db"
	"github.com/pessom/nerdui/internal/webhooks"
)

// TestProcedures: a procedure runs its stages as the caller by hand and as its owner from a
// webhook; callers and owners without the steps' permissions are refused (#83, ADR-0081).
func TestProcedures(t *testing.T) {
	ctx := context.Background()
	compose := &recordCompose{}
	envs := environment.NewRegistry(environment.Local(deployRuntime{compose: compose}, "default"))
	manager := jobs.NewManager()
	schedules, _ := itemServices(ctx, t, envs)
	schedules.Jobs = manager
	srv := newTestServer(t, Config{
		Environments: envs, Jobs: manager, Schedules: schedules,
		Stacks:     &stacks.Service{Dir: t.TempDir()},
		Procedures: &procedures.Service{},
		Webhooks:   &webhooks.Service{Environments: envs, Jobs: manager},
	})
	_, admin, err := lastAuth.Login(ctx, "admin", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	// A deployer may run and write procedures and deploy stacks; a runner only run them.
	newUser := func(name string, perms ...authz.Action) auth.Issued {
		t.Helper()
		if _, err := lastAuth.CreateRole(ctx, func(authz.Action) bool { return true }, name, "", perms); err != nil {
			t.Fatal(err)
		}
		hash, _ := auth.HashPassword(testPassword, auth.Argon2Params{Memory: 64, Time: 1, Threads: 1, SaltLen: 16, KeyLen: 32})
		if _, err := lastStore.Write().CreateUser(ctx, db.CreateUserParams{Username: name, PasswordHash: hash, Role: name, Now: time.Now().Unix()}); err != nil {
			t.Fatal(err)
		}
		_, is, err := lastAuth.Login(ctx, name, testPassword, auth.Client{})
		if err != nil {
			t.Fatal(err)
		}
		return is
	}
	deployer := newUser("deployer", authz.ProceduresRead, authz.ProceduresWrite, authz.ProceduresRun,
		authz.StacksRead, authz.StacksWrite, authz.StacksDeploy)
	runner := newUser("runner", authz.ProceduresRead, authz.ProceduresRun)

	if code, out := apiCall(ctx, t, srv.URL, admin, http.MethodPost, "/api/v1/environments/local/stacks",
		map[string]any{"name": "web", "compose": "services:\n  web:\n    image: nginx\n"}); code != http.StatusCreated {
		t.Fatalf("create stack = %d %v", code, out)
	}
	proc := map[string]any{"name": "release", "stages": []map[string]any{
		{"name": "Deploy", "steps": []map[string]any{{"kind": "stack", "environment": "local", "target": "w*", "action": "redeploy"}}},
		{"steps": []map[string]any{{"kind": "notify", "title": "Released"}}},
	}}
	// Saving needs the steps' permissions.
	if code, out := apiCall(ctx, t, srv.URL, runner, http.MethodPost, "/api/v1/procedures", proc); code != http.StatusForbidden {
		t.Errorf("save by runner = %d %v", code, out)
	}
	code, saved := apiCall(ctx, t, srv.URL, deployer, http.MethodPost, "/api/v1/procedures", proc)
	if code != http.StatusCreated || saved["owner"] != "deployer" {
		t.Fatalf("save = %d %v", code, saved)
	}
	id := fmt.Sprint(saved["id"])

	wait := func(is auth.Issued, jobID string) map[string]any {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			_, j := apiCall(ctx, t, srv.URL, is, http.MethodGet, "/api/v1/jobs/"+jobID, nil)
			if j["status"] != "running" {
				return j
			}
			if time.Now().After(deadline) {
				t.Fatalf("job still running: %v", j)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	// By hand: the caller needs the steps' permissions too.
	if code, out := apiCall(ctx, t, srv.URL, runner, http.MethodPost, "/api/v1/procedures/"+id+"/run", nil); code != http.StatusForbidden ||
		!strings.Contains(fmt.Sprint(out), "stacks:deploy") {
		t.Errorf("run by runner = %d %v", code, out)
	}
	code, out := apiCall(ctx, t, srv.URL, deployer, http.MethodPost, "/api/v1/procedures/"+id+"/run", nil)
	if code != http.StatusAccepted {
		t.Fatalf("run = %d %v", code, out)
	}
	j := wait(deployer, out["job"].(map[string]any)["id"].(string))
	if j["status"] != "succeeded" || j["user"] != "deployer" {
		t.Fatalf("run job = %v", j)
	}
	if got := compose.recorded(); !strings.Contains(got, "default/web:up") {
		t.Errorf("compose runs = %q", got)
	}
	_, got := apiCall(ctx, t, srv.URL, admin, http.MethodGet, "/api/v1/procedures/"+id, nil)
	if got["lastStatus"] != "succeeded" || got["lastJob"] != j["id"] {
		t.Errorf("last run = %v", got)
	}

	// From nerduictl, with the deployer's API key.
	_, key, err := lastAuth.CreateAPIKey(ctx, int64(saved["ownerId"].(float64)), "ci", auth.KeyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("NERDUICTL_CONFIG", t.TempDir()+"/config.json")
	t.Setenv("NERDUI_SERVER", srv.URL)
	t.Setenv("NERDUI_TOKEN", key)
	var cliOut, cliErr bytes.Buffer
	if code := cli.Run(ctx, []string{"procedure", "run", "release"}, strings.NewReader(""), &cliOut, &cliErr); code != 0 ||
		!strings.Contains(cliErr.String(), "== Deploy") {
		t.Errorf("nerduictl procedure run = %d %q %q", code, cliOut.String(), cliErr.String())
	}

	// From a webhook: as the owner.
	code, hook := apiCall(ctx, t, srv.URL, admin, http.MethodPost, "/api/v1/webhooks", map[string]any{
		"name": "release", "environment": "", "namespace": "", "targetKind": "procedure", "target": id, "action": "run", "enabled": true,
	})
	if code != http.StatusCreated {
		t.Fatalf("create webhook = %d %v", code, hook)
	}
	callHook := func() (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+hook["path"].(string), nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return resp.StatusCode, body
	}
	code, called := callHook()
	if code != http.StatusAccepted {
		t.Fatalf("webhook = %d %v", code, called)
	}
	if j := wait(admin, called["job"].(string)); j["status"] != "succeeded" || j["user"] != "webhook release" {
		t.Errorf("webhook job = %v", j)
	}

	// From a schedule: as the owner too.
	code, sched := apiCall(ctx, t, srv.URL, admin, http.MethodPost, "/api/v1/schedules", map[string]any{
		"name": "nightly release", "kind": "procedure.run", "target": id, "cron": "@daily", "enabled": true,
	})
	if code != http.StatusCreated {
		t.Fatalf("create schedule = %d %v", code, sched)
	}
	code, ran := apiCall(ctx, t, srv.URL, admin, http.MethodPost, fmt.Sprintf("/api/v1/schedules/%v/run", sched["id"]), nil)
	if code != http.StatusAccepted {
		t.Fatalf("run schedule = %d %v", code, ran)
	}
	if j := wait(admin, ran["job"].(map[string]any)["id"].(string)); j["status"] != "succeeded" || j["user"] != "schedule nightly release" {
		t.Errorf("schedule job = %v", j)
	}

	// The owner lost stacks:deploy: runs without a person fail.
	if _, err := lastAuth.UpdateRole(ctx, func(authz.Action) bool { return true }, "deployer", "",
		[]authz.Action{authz.ProceduresRead, authz.ProceduresWrite, authz.ProceduresRun, authz.StacksRead}); err != nil {
		t.Fatal(err)
	}
	if code, called := callHook(); code == http.StatusAccepted || !strings.Contains(fmt.Sprint(called), "stacks:deploy") {
		t.Errorf("webhook after the owner lost a permission = %d %v", code, called)
	}
}

// TestProcedureScripts: a script step calls the API as the run's user, with that user's
// permissions and never administration (#84, ADR-0082).
func TestProcedureScripts(t *testing.T) {
	ctx := context.Background()
	compose := &recordCompose{}
	envs := environment.NewRegistry(environment.Local(deployRuntime{compose: compose}, "default"))
	manager := jobs.NewManager()
	srv := newTestServer(t, Config{
		Environments: envs, Jobs: manager,
		Stacks:     &stacks.Service{Dir: t.TempDir()},
		Procedures: &procedures.Service{},
	})
	_, admin, err := lastAuth.Login(ctx, "admin", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lastAuth.CreateRole(ctx, func(authz.Action) bool { return true }, "scripter", "",
		[]authz.Action{authz.ProceduresRead, authz.ProceduresWrite, authz.ProceduresRun, authz.StacksRead}); err != nil {
		t.Fatal(err)
	}
	hash, _ := auth.HashPassword(testPassword, auth.Argon2Params{Memory: 64, Time: 1, Threads: 1, SaltLen: 16, KeyLen: 32})
	if _, err := lastStore.Write().CreateUser(ctx, db.CreateUserParams{Username: "sam", PasswordHash: hash, Role: "scripter", Now: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	_, sam, err := lastAuth.Login(ctx, "sam", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	if code, out := apiCall(ctx, t, srv.URL, admin, http.MethodPost, "/api/v1/environments/local/stacks",
		map[string]any{"name": "web", "compose": "services:\n  web:\n    image: nginx\n"}); code != http.StatusCreated {
		t.Fatalf("create stack = %d %v", code, out)
	}
	script := `
		const stacks = nerdui.get("environments/local/stacks").stacks;
		log("stacks:", stacks.map(s => s.name).join(","));
		try {
			nerdui.post("schedules", { name: "x", kind: "prune", cron: "@daily" });
			log("settings: allowed");
		} catch (e) { log("settings: refused"); }
		nerdui.run("POST", "environments/local/stacks/web/up", {});
		log("deployed");
	`
	save := func(is auth.Issued, name string) string {
		t.Helper()
		code, p := apiCall(ctx, t, srv.URL, is, http.MethodPost, "/api/v1/procedures", map[string]any{
			"name": name, "stages": []map[string]any{{"steps": []map[string]any{{"kind": "script", "script": script}}}},
		})
		if code != http.StatusCreated {
			t.Fatalf("save %s = %d %v", name, code, p)
		}
		return fmt.Sprint(p["id"])
	}
	run := func(is auth.Issued, id string) (map[string]any, string) {
		t.Helper()
		code, out := apiCall(ctx, t, srv.URL, is, http.MethodPost, "/api/v1/procedures/"+id+"/run", nil)
		if code != http.StatusAccepted {
			t.Fatalf("run = %d %v", code, out)
		}
		jobID := out["job"].(map[string]any)["id"].(string)
		deadline := time.Now().Add(20 * time.Second)
		for {
			j, ok := manager.Get(jobID)
			if ok && j.Done() {
				o, _ := manager.Output(jobID)
				return map[string]any{"status": j.Status}, o
			}
			if time.Now().After(deadline) {
				t.Fatalf("job still running")
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	// The admin's script deploys, but may not change settings.
	j, out := run(admin, save(admin, "admin script"))
	if j["status"] != "succeeded" || !strings.Contains(out, "stacks: web") || !strings.Contains(out, "settings: refused") || !strings.Contains(out, "deployed") {
		t.Errorf("admin script = %v\n%s", j, out)
	}
	if !strings.Contains(compose.recorded(), "default/web:up") {
		t.Errorf("compose = %q", compose.recorded())
	}
	// sam may read stacks but not deploy: the script fails at the deploy.
	j, out = run(sam, save(sam, "sam script"))
	if j["status"] != "failed" || !strings.Contains(out, "stacks: web") || !strings.Contains(out, "stacks:deploy") || strings.Contains(out, "deployed") {
		t.Errorf("sam script = %v\n%s", j, out)
	}
}
