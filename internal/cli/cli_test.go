// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAPI answers routes "METHOD /path" with handlers and records the requests.
type fakeAPI struct {
	mu     sync.Mutex
	calls  []string
	bodies map[string]string
	routes map[string]http.HandlerFunc
}

func newFakeAPI(t *testing.T, routes map[string]http.HandlerFunc) (*fakeAPI, string) {
	t.Helper()
	f := &fakeAPI{routes: routes, bodies: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Served under a base path too, as behind a reverse proxy.
		key := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/nerdui")
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls = append(f.calls, key+"?"+r.URL.RawQuery)
		f.bodies[key] = string(b)
		f.mu.Unlock()
		if h, ok := f.routes[key]; ok {
			if key != "POST /api/v1/auth/device" && key != "POST /api/v1/auth/device/token" &&
				r.Header.Get("Authorization") != "Bearer nerdui_key" {
				writeJSON(w, http.StatusUnauthorized, errBody("unauthenticated", "authentication required"))
				return
			}
			h(w, r)
			return
		}
		writeJSON(w, http.StatusNotFound, errBody("not_found", "no route "+key))
	}))
	t.Cleanup(srv.Close)
	return f, srv.URL
}

func (f *fakeAPI) body(key string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bodies[key]
}

func errBody(code, msg string) map[string]any {
	return map[string]any{"error": map[string]string{"code": code, "message": msg}}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func reply(status int, v any) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, status, v) }
}

// run runs nerduictl with a config file in a temporary directory.
func run(t *testing.T, cfgDir, stdin string, args ...string) (int, string, string) {
	t.Helper()
	t.Setenv("NERDUICTL_CONFIG", filepath.Join(cfgDir, "config.json"))
	t.Setenv("NERDUI_SERVER", "")
	t.Setenv("NERDUI_TOKEN", "")
	var out, errOut bytes.Buffer
	code := Run(context.Background(), args, strings.NewReader(stdin), &out, &errOut)
	return code, out.String(), errOut.String()
}

var me = reply(http.StatusOK, map[string]any{"user": map[string]any{"username": "admin"}})

func TestLoginWithDevice(t *testing.T) {
	pollWait = func(time.Duration) {}
	defer func() { pollWait = func(d time.Duration) { time.Sleep(d) } }()
	polls := 0
	f, url := newFakeAPI(t, map[string]http.HandlerFunc{
		"POST /api/v1/auth/device": reply(http.StatusOK, map[string]any{
			"deviceCode": "dev", "userCode": "BCDF-GHJK", "verificationPath": "device?code=BCDF-GHJK",
			"expiresIn": 600, "interval": 5,
		}),
		"POST /api/v1/auth/device/token": func(w http.ResponseWriter, _ *http.Request) {
			polls++
			switch polls {
			case 1:
				writeJSON(w, http.StatusBadRequest, errBody("authorization_pending", "waiting"))
			case 2:
				writeJSON(w, http.StatusBadRequest, errBody("slow_down", "slow"))
			default:
				writeJSON(w, http.StatusOK, map[string]string{"key": "nerdui_key"})
			}
		},
		"GET /api/v1/auth/me": me,
	})
	dir := t.TempDir()
	code, out, errOut := run(t, dir, "", "login", url+"/nerdui", "--no-browser", "--name", "lab")
	if code != 0 {
		t.Fatalf("login = %d %s %s", code, out, errOut)
	}
	if !strings.Contains(errOut, "BCDF-GHJK") || !strings.Contains(errOut, url+"/nerdui/device?code=BCDF-GHJK") {
		t.Errorf("prompt = %q", errOut)
	}
	if !strings.Contains(f.body("POST /api/v1/auth/device"), `"client":"nerduictl"`) {
		t.Errorf("start body = %s", f.body("POST /api/v1/auth/device"))
	}
	if !strings.Contains(out, `context "lab" is current`) {
		t.Errorf("out = %q", out)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	if !strings.Contains(string(b), `"token": "nerdui_key"`) || !strings.Contains(string(b), `"current": "lab"`) {
		t.Errorf("config = %s", b)
	}
	if st, err := os.Stat(filepath.Join(dir, "config.json")); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("config mode = %v %v", st.Mode(), err)
	}

	// A sign-in page elsewhere is refused, not opened.
	f.routes["POST /api/v1/auth/device"] = reply(http.StatusOK, map[string]any{
		"deviceCode": "dev", "userCode": "BCDF-GHJK", "verificationPath": "file:///etc/passwd",
		"expiresIn": 600, "interval": 5,
	})
	if code, _, errOut := run(t, dir, "", "login", url); code != 1 || !strings.Contains(errOut, "elsewhere") {
		t.Errorf("login with a foreign page = %d %s", code, errOut)
	}
	f.routes["POST /api/v1/auth/device"] = reply(http.StatusOK, map[string]any{
		"deviceCode": "dev", "userCode": "BCDF-GHJK", "verificationPath": "device?code=BCDF-GHJK",
		"expiresIn": 600, "interval": 5,
	})

	// Refused.
	polls = 0
	f.routes["POST /api/v1/auth/device/token"] = reply(http.StatusBadRequest, errBody("access_denied", "no"))
	if code, _, errOut := run(t, dir, "", "login", url, "--no-browser"); code != 1 || !strings.Contains(errOut, "refused") {
		t.Errorf("refused login = %d %s", code, errOut)
	}
}

func TestCommands(t *testing.T) {
	const id1 = "aaaa1111bbbb2222cccc3333dddd4444eeee5555ffff6666aaaa7777bbbb8888"
	const id2 = "aaaa9999bbbb2222cccc3333dddd4444eeee5555ffff6666aaaa7777bbbb8888"
	containers := map[string]any{"namespace": "default", "containers": []map[string]any{
		{"id": id1, "name": "web", "namespace": "default", "image": "nginx", "state": "running", "createdAt": "2027-03-01T10:00:00Z",
			"ports": []map[string]any{{"hostPort": 8080, "containerPort": 80, "protocol": "tcp"}}},
		{"id": id2, "name": "old", "namespace": "default", "image": "redis", "state": "exited", "createdAt": "2027-03-01T10:00:00Z", "ports": []any{}},
	}}
	f, url := newFakeAPI(t, map[string]http.HandlerFunc{
		"GET /api/v1/auth/me":                                        me,
		"GET /api/v1/environments/edge/containers":                   reply(http.StatusOK, containers),
		"POST /api/v1/environments/edge/containers/" + id1 + "/stop": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
		"GET /api/v1/environments/edge/containers/" + id1 + "/logs": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "line 1\nline 2\n")
		},
		"GET /api/v1/environments/edge/stacks/web/files/compose": reply(http.StatusNotFound, errBody("not_found", "no stack")),
		"POST /api/v1/environments/edge/stacks":                  reply(http.StatusCreated, map[string]any{"name": "web"}),
		"GET /api/v1/environments/edge/stacks/api/files/compose": reply(http.StatusOK, map[string]any{"version": "v1"}),
		"PUT /api/v1/environments/edge/stacks/api/files/compose": reply(http.StatusOK, map[string]any{}),
		"POST /api/v1/environments/edge/stacks/web/up":           reply(http.StatusAccepted, map[string]any{"job": map[string]any{"id": "j1"}}),
		"POST /api/v1/environments/edge/stacks/api/up":           reply(http.StatusAccepted, map[string]any{"job": map[string]any{"id": "j2"}}),
		"POST /api/v1/environments/edge/stacks/api/down":         reply(http.StatusConflict, errBody("conflict", "a job of the stack is running")),
		"GET /api/v1/environments":                               reply(http.StatusOK, map[string]any{"environments": []map[string]any{{"id": "edge", "name": "Edge", "kind": "agent", "tags": []string{"prod"}}}}),
	})
	dir := t.TempDir()
	if code, _, errOut := run(t, dir, "nerdui_key\n", "login", url, "--token", "-", "--default-env", "edge"); code != 0 {
		t.Fatalf("login = %d %s", code, errOut)
	}

	if code, out, _ := run(t, dir, "", "ps"); code != 0 || !strings.Contains(out, "web") || strings.Contains(out, "old") || !strings.Contains(out, "8080->80/tcp") {
		t.Errorf("ps = %d %q", code, out)
	}
	if code, out, _ := run(t, dir, "", "ps", "-a", "-o", "json"); code != 0 || !strings.Contains(out, `"name": "old"`) {
		t.Errorf("ps -a -o json = %d %q", code, out)
	}
	// By name, by prefix; an ambiguous prefix is refused.
	if code, out, errOut := run(t, dir, "", "container", "stop", "web"); code != 0 || out != "web\n" {
		t.Errorf("stop web = %d %q %q", code, out, errOut)
	}
	if code, _, errOut := run(t, dir, "", "container", "stop", "aaaa"); code != 1 || !strings.Contains(errOut, "matches 2 containers") {
		t.Errorf("stop aaaa = %d %q", code, errOut)
	}
	if code, out, _ := run(t, dir, "", "logs", "aaaa1", "--tail", "5"); code != 0 || out != "line 1\nline 2\n" {
		t.Errorf("logs = %d %q", code, out)
	}

	// Deploy creates a new stack, updates an existing one, and starts up detached.
	compose := filepath.Join(dir, "compose.yaml")
	_ = os.WriteFile(compose, []byte("services: {web: {image: nginx}}\n"), 0o600)
	if code, out, errOut := run(t, dir, "", "stack", "deploy", "web", "-f", compose, "-d"); code != 0 || out != "j1\n" || !strings.Contains(errOut, "created") {
		t.Errorf("deploy web = %d %q %q", code, out, errOut)
	}
	if b := f.body("POST /api/v1/environments/edge/stacks"); !strings.Contains(b, `"name":"web"`) || !strings.Contains(b, "nginx") {
		t.Errorf("create body = %s", b)
	}
	if code, out, errOut := run(t, dir, "services: {}\n", "stack", "deploy", "api", "-f", "-", "-d", "--pull"); code != 0 || out != "j2\n" || !strings.Contains(errOut, "updated") {
		t.Errorf("deploy api = %d %q %q", code, out, errOut)
	}
	if b := f.body("PUT /api/v1/environments/edge/stacks/api/files/compose"); !strings.Contains(b, `"version":"v1"`) {
		t.Errorf("put body = %s", b)
	}
	if b := f.body("POST /api/v1/environments/edge/stacks/api/up"); b != `{"pull":true}` {
		t.Errorf("up body = %s", b)
	}
	if code, _, errOut := run(t, dir, "", "stack", "down", "api"); code != 1 || !strings.Contains(errOut, "a job of the stack is running") {
		t.Errorf("down = %d %q", code, errOut)
	}

	// --env overrides the context; api prints the raw answer.
	if code, _, errOut := run(t, dir, "", "-e", "other", "ps"); code != 1 || !strings.Contains(errOut, "no route") {
		t.Errorf("ps -e other = %d %q", code, errOut)
	}
	if code, out, _ := run(t, dir, "", "api", "GET", "/environments"); code != 0 || !strings.Contains(out, `"id":"edge"`) {
		t.Errorf("api = %d %q", code, out)
	}
	if code, out, _ := run(t, dir, "", "env", "ls"); code != 0 || !strings.Contains(out, "prod") {
		t.Errorf("env ls = %d %q", code, out)
	}

	// Without a context, and with a wrong key.
	if code, _, errOut := run(t, t.TempDir(), "", "ps"); code != 1 || !strings.Contains(errOut, "not signed in") {
		t.Errorf("ps without login = %d %q", code, errOut)
	}
	t.Setenv("NERDUICTL_CONFIG", filepath.Join(dir, "config.json"))
	t.Setenv("NERDUI_TOKEN", "nerdui_wrong")
	var out, errOut bytes.Buffer
	if code := Run(context.Background(), []string{"ps"}, strings.NewReader(""), &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "nerduictl login") {
		t.Errorf("ps with a wrong key = %d %q", code, errOut.String())
	}

	// logout forgets the context.
	if code, _, _ := run(t, dir, "", "logout"); code != 0 {
		t.Errorf("logout = %d", code)
	}
	if code, _, _ := run(t, dir, "", "ps"); code != 1 {
		t.Errorf("ps after logout = %d", code)
	}
}
