// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build unix

package stacks

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// withUmask runs the test under the systemd unit's umask.
func withUmask(t *testing.T, mask int) {
	t.Helper()
	old := syscall.Umask(mask)
	t.Cleanup(func() { syscall.Umask(old) })
}

func perm(t *testing.T, p string) fs.FileMode {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// TestShareFiles: stack files are readable by containers running as another user; .env files
// stay private and .git is left alone (#387).
func TestShareFiles(t *testing.T) {
	dir := t.TempDir()
	for p, mode := range map[string]fs.FileMode{
		"compose.yaml": 0o600, "grafana/provisioning/datasources/ds.yaml": 0o600,
		".env": 0o644, ".env.bak": 0o640, ".git/config": 0o600, "run.sh": 0o700,
	} {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), mode); err != nil {
			t.Fatal(err)
		}
		_ = os.Chmod(full, mode)
		_ = os.Chmod(filepath.Dir(full), 0o700)
	}
	_ = os.Chmod(dir, 0o700)
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := ShareFiles(dir); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]fs.FileMode{
		".": 0o755, "compose.yaml": 0o644, "grafana": 0o755, "grafana/provisioning/datasources": 0o755,
		"grafana/provisioning/datasources/ds.yaml": 0o644, "run.sh": 0o744,
		".env": 0o600, ".env.bak": 0o600, ".git": 0o700, ".git/config": 0o600,
	} {
		if got := perm(t, filepath.Join(dir, p)); got != want {
			t.Errorf("%s: %o, want %o", p, got, want)
		}
	}
}

// TestStackFilesUnderUmask: stacks created, written and adopted under a 0077 umask are
// readable by containers; the stacks directory itself stays private (#387).
func TestStackFilesUnderUmask(t *testing.T) {
	withUmask(t, 0o077)
	s := &Service{Dir: filepath.Join(t.TempDir(), "stacks")}
	ctx := context.Background()
	def, err := s.Create(ctx, "grafana", []byte("services: {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := WritePath(def, "provisioning/datasources/ds.yaml", []byte("apiVersion: 1\n"), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteFile(def, FileEnv, []byte("PASSWORD=x\n"), ""); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]fs.FileMode{
		"..": 0o700, ".": 0o755, "compose.yaml": 0o644, "provisioning": 0o755, "provisioning/datasources": 0o755,
		"provisioning/datasources/ds.yaml": 0o644, ".env": 0o600,
	} {
		if got := perm(t, filepath.Join(def.Dir, p)); got != want {
			t.Errorf("%s: %o, want %o", p, got, want)
		}
	}

	// Files written before the fix are shared at start, the stacks directory is not.
	old := filepath.Join(s.Dir, "old")
	if err := os.MkdirAll(filepath.Join(old, "conf"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "conf", "a.yml"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ShareAll(s.Dir); err != nil {
		t.Fatal(err)
	}
	if perm(t, filepath.Join(old, "conf", "a.yml")) != 0o644 || perm(t, filepath.Join(old, "conf")) != 0o755 || perm(t, s.Dir) != 0o700 {
		t.Errorf("after ShareAll: %o %o %o", perm(t, filepath.Join(old, "conf", "a.yml")), perm(t, filepath.Join(old, "conf")), perm(t, s.Dir))
	}
	if err := ShareAll(filepath.Join(t.TempDir(), "missing")); err != nil {
		t.Errorf("missing dir: %v", err)
	}

	// Files of external stacks keep their permissions.
	ext := t.TempDir()
	if err := os.WriteFile(filepath.Join(ext, "compose.yaml"), []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := shareKept(Definition{Dir: ext, File: "compose.yaml", Mode: ModeExternal}); err != nil || perm(t, filepath.Join(ext, "compose.yaml")) != 0o600 {
		t.Errorf("external: %v %o", err, perm(t, filepath.Join(ext, "compose.yaml")))
	}
}
