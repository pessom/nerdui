// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package gitops

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, c := range files {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"local/stacks/web/compose.yaml": "services: {web: {image: nginx}}\n",
		"local/stacks/web/stack.yaml":   "name: ignored\nmode: managed\nvariables:\n  PUBLIC: v\nsecrets: [TOKEN]\n",
		"local/stacks/demo/stack.yaml":  "mode: git\ngit:\n  url: https://git.example/demo.git\n  ref: main\n",
		"edge/stacks/api/compose.yml":   "services: {}\n",
		"README.md":                     "notes",
		".git/config":                   "",
	})
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got["local"]) != 2 || len(got["edge"]) != 1 {
		t.Fatalf("loaded %+v", got)
	}
	web := got["local"][1]
	if web.Name != "web" || web.ComposeFile != "compose.yaml" || web.Variables["PUBLIC"] != "v" || web.Secrets[0] != "TOKEN" {
		t.Fatalf("web = %+v", web)
	}
	if demo := got["local"][0]; demo.Mode != ModeGit || demo.Git.URL == "" {
		t.Fatalf("demo = %+v", demo)
	}
	if api := got["edge"][0]; api.ComposeFile != "compose.yml" || api.Mode != ModeManaged {
		t.Fatalf("api = %+v", api)
	}

	write(t, dir, map[string]string{"local/stacks/broken/stack.yaml": "mode: managed\n"})
	if _, err := Load(dir); err == nil {
		t.Fatal("a stack without a compose file was accepted")
	}
}

func TestDiff(t *testing.T) {
	desired := []Stack{
		{Name: "new", Mode: ModeManaged, ComposeFile: "compose.yaml", Compose: "a", Variables: map[string]string{"X": "1"}, Secrets: []string{"S"}},
		{Name: "same", Mode: ModeManaged, ComposeFile: "compose.yaml", Compose: "same\n"},
		{Name: "changed", Mode: ModeManaged, ComposeFile: "compose.yaml", Compose: "v2", Variables: map[string]string{"A": "2", "B": "x"}, Secrets: []string{"K"}},
		{Name: "git", Mode: ModeGit, Git: &Git{URL: "https://g/x.git", Ref: "main"}},
		{Name: "moved", Mode: ModeGit, Git: &Git{URL: "https://g/new.git"}},
		{Name: "kind", Mode: ModeGit, Git: &Git{URL: "https://g/k.git"}},
	}
	current := []Stack{
		{Name: "same", Mode: ModeManaged, ComposeFile: "compose.yaml", Compose: "same"},
		{Name: "changed", Mode: ModeManaged, ComposeFile: "compose.yaml", Compose: "v1", Variables: map[string]string{"A": "1"}, Secrets: []string{"B"}},
		{Name: "git", Mode: ModeGit, Git: &Git{URL: "https://g/x.git", Ref: "main"}},
		{Name: "moved", Mode: ModeGit, Git: &Git{URL: "https://g/old.git"}},
		{Name: "kind", Mode: ModeManaged},
		{Name: "old", Mode: ModeManaged},
	}
	changes := Diff("local", desired, current)
	byStack := map[string]Change{}
	for _, c := range changes {
		byStack[c.Stack] = c
	}
	if len(changes) != 5 {
		t.Fatalf("changes %+v", changes)
	}
	if c := byStack["new"]; c.Action != ActionCreate || len(c.MissingSecrets) != 1 {
		t.Errorf("new %+v", c)
	}
	if c := byStack["changed"]; c.Action != ActionUpdate || len(c.Details) != 3 || c.MissingSecrets[0] != "K" {
		// compose, A changed, B secret on the host (kept)
		t.Errorf("changed %+v", c)
	}
	if c := byStack["moved"]; c.Action != ActionConflict {
		t.Errorf("moved %+v", c)
	}
	if c := byStack["kind"]; c.Action != ActionConflict {
		t.Errorf("kind %+v", c)
	}
	if c := byStack["old"]; c.Action != ActionExtra {
		t.Errorf("old %+v", c)
	}
	if _, ok := byStack["same"]; ok {
		t.Error("unchanged stack listed")
	}
}
