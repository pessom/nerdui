// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package gitrepo

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// TestPublish commits directories into a branch of an empty repository, replaces them later,
// keeps other files and commits nothing when nothing changed (#41).
func TestPublish(t *testing.T) {
	ctx := context.Background()
	bare := filepath.Join(t.TempDir(), "config.git")
	if _, err := git.PlainInit(bare, true); err != nil {
		t.Fatal(err)
	}
	o := Options{URL: "file://" + bare, AllowFile: true}
	work := func() string { return filepath.Join(t.TempDir(), "work") }
	pub := func(files map[string][]byte, dirs ...string) (Commit, bool) {
		t.Helper()
		c, changed, err := Publish(ctx, work(), o, Publication{
			Branch: "main", Dirs: dirs, Files: files, Message: "nerdui: stacks", Name: "nerdui", Email: "nerdui@localhost", Now: time.Now(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return c, changed
	}
	first, changed := pub(map[string][]byte{"local/stacks/web/compose.yaml": []byte("v1"), "local/stacks/db/compose.yaml": []byte("db")}, "local")
	if !changed || first.Hash == "" {
		t.Fatalf("first = %+v %v", first, changed)
	}
	pub(map[string][]byte{"edge/stacks/api/compose.yaml": []byte("api")}, "edge")
	if _, changed := pub(map[string][]byte{"edge/stacks/api/compose.yaml": []byte("api")}, "edge"); changed {
		t.Fatal("committed without changes")
	}
	// Replacing "local" drops the stack that is gone and keeps "edge".
	pub(map[string][]byte{"local/stacks/web/compose.yaml": []byte("v2")}, "local")

	check := filepath.Join(t.TempDir(), "check")
	if _, _, err := Clone(ctx, check, Options{URL: o.URL, Ref: "main", AllowFile: true}); err != nil {
		t.Fatal(err)
	}
	read := func(p string) string { b, _ := os.ReadFile(filepath.Join(check, p)); return string(b) }
	if read("local/stacks/web/compose.yaml") != "v2" || read("edge/stacks/api/compose.yaml") != "api" {
		t.Fatalf("files: web %q, api %q", read("local/stacks/web/compose.yaml"), read("edge/stacks/api/compose.yaml"))
	}
	if _, err := os.Stat(filepath.Join(check, "local/stacks/db")); !os.IsNotExist(err) {
		t.Fatalf("removed stack kept: %v", err)
	}
	repo, _ := git.PlainOpen(bare)
	ref, err := repo.Reference(plumbing.NewBranchReferenceName("main"), true)
	if err != nil {
		t.Fatal(err)
	}
	iter, err := repo.Log(&git.LogOptions{From: ref.Hash()})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	_ = iter.ForEach(func(*object.Commit) error { n++; return nil })
	if n != 3 {
		t.Fatalf("commits = %d, want 3", n)
	}

	// Files must stay inside the published directories.
	if _, _, err := Publish(ctx, work(), o, Publication{Branch: "main", Dirs: []string{"local"}, Files: map[string][]byte{"../x": nil}}); err == nil {
		t.Fatal("a file outside the directories was accepted")
	}
}
