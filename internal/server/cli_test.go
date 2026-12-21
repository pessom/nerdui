// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/cli"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/stacks"
)

// TestCLI drives nerduictl against the server: sign-in with an API key, a stack deployed from
// a file with its job's output streamed, and a failing deploy's exit code (#88).
func TestCLI(t *testing.T) {
	ctx := context.Background()
	compose := &recordCompose{}
	srv := newTestServer(t, Config{
		Environments: environment.NewRegistry(environment.Local(deployRuntime{compose: compose}, "default")),
		Stacks:       &stacks.Service{Dir: t.TempDir()},
	})
	admin, _, err := lastAuth.Login(ctx, "admin", testPassword, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := lastAuth.CreateAPIKey(ctx, admin.ID, "ci", auth.KeyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("NERDUICTL_CONFIG", filepath.Join(dir, "config.json"))
	t.Setenv("NERDUI_SERVER", "")
	t.Setenv("NERDUI_TOKEN", "")
	run := func(stdin string, args ...string) (int, string, string) {
		t.Helper()
		var out, errOut bytes.Buffer
		code := cli.Run(ctx, args, strings.NewReader(stdin), &out, &errOut)
		return code, out.String(), errOut.String()
	}

	if code, out, errOut := run(key+"\n", "login", srv.URL, "--token", "-", "--name", "test"); code != 0 || !strings.Contains(out, "as admin") {
		t.Fatalf("login = %d %q %q", code, out, errOut)
	}
	if code, out, _ := run("", "env", "ls"); code != 0 || !strings.Contains(out, "local") {
		t.Errorf("env ls = %d %q", code, out)
	}
	file := filepath.Join(dir, "compose.yaml")
	if err := os.WriteFile(file, []byte("services:\n  web:\n    image: nginx\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run("", "stack", "deploy", "web", "-f", file)
	if code != 0 || !strings.Contains(errOut, "Stack web created") || !strings.Contains(errOut, "up done") {
		t.Fatalf("deploy = %d %q %q", code, out, errOut)
	}
	if got := compose.recorded(); got != "default/web:up" {
		t.Errorf("compose runs = %q", got)
	}
	// Again: the file is replaced, not created.
	if code, _, errOut := run("", "stack", "deploy", "web", "-f", file, "--no-up"); code != 0 || !strings.Contains(errOut, "Stack web updated") {
		t.Errorf("redeploy = %d %q", code, errOut)
	}
	if code, out, _ := run("", "stack", "ls", "-o", "json"); code != 0 || !strings.Contains(out, `"name": "web"`) {
		t.Errorf("stack ls = %d %q", code, out)
	}
	// A failed job fails the command.
	compose.fail = "pull access denied"
	if code, _, errOut := run("", "stack", "up", "web"); code != 1 || !strings.Contains(errOut, "failed") {
		t.Errorf("failing up = %d %q", code, errOut)
	}
	if code, out, _ := run("", "job", "ls"); code != 0 || strings.Count(out, "\n") < 3 {
		t.Errorf("job ls = %d %q", code, out)
	}
}
