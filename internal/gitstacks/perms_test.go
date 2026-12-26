// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build unix

package gitstacks

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestCheckoutReadableUnderUmask: a Git stack cloned and pulled under the systemd unit's 0077
// umask can be read by containers running as another user (#387).
func TestCheckoutReadableUnderUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(old) })
	ctx := context.Background()
	src := newSource(t)
	src.commit(map[string]string{"compose.yaml": "services: {}\n", "grafana/provisioning/ds.yaml": "a: 1\n"}, "first")
	s := newService(t)
	req, err := s.Check(ctx, CreateRequest{Name: "mon", URL: "file://" + src.dir, Ref: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, req); err != nil {
		t.Fatal(err)
	}
	check := func(file string) {
		t.Helper()
		clone := filepath.Join(s.Dir, "mon")
		for p, want := range map[string]os.FileMode{
			".": 0o755, "grafana": 0o755, "grafana/provisioning": 0o755, file: 0o644, ".git": 0o700,
		} {
			fi, err := os.Stat(filepath.Join(clone, p))
			if err != nil {
				t.Fatal(err)
			}
			if got := fi.Mode().Perm(); got&want != want || (p == ".git" && got != 0o700) {
				t.Errorf("%s: %o, want %o", p, got, want)
			}
		}
	}
	check("grafana/provisioning/ds.yaml")
	src.commit(map[string]string{"grafana/provisioning/new.yaml": "b: 2\n"}, "second")
	if _, _, _, err := s.Pull(ctx, "mon"); err != nil {
		t.Fatal(err)
	}
	check("grafana/provisioning/new.yaml")
}
