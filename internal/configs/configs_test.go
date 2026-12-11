// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build unix

package configs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/store"
)

func TestValidFiles(t *testing.T) {
	got, err := ValidFiles([]File{{Path: "nginx/default.conf", Content: []byte("x")}, {Path: "app.env", Mode: 0o600}})
	if err != nil || got[0].Mode != 0o644 || got[1].Mode != 0o600 {
		t.Fatalf("ValidFiles = %+v, %v", got, err)
	}
	for name, files := range map[string][]File{
		"none":      {},
		"absolute":  {{Path: "/etc/passwd"}},
		"parent":    {{Path: "../x"}},
		"dot parts": {{Path: "a/./b"}},
		"twice":     {{Path: "a"}, {Path: "a"}},
		"file+dir":  {{Path: "a"}, {Path: "a/b"}},
		"reserved":  {{Path: ".nerdui-x"}},
		"mode":      {{Path: "a", Mode: 0o4755}},
		"too big":   {{Path: "a", Content: make([]byte, MaxTotalSize+1)}},
	} {
		if _, err := ValidFiles(files); !errdefs.IsInvalidArgument(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if ValidName("Bad Name") == nil || ValidName("web-1.conf") != nil {
		t.Error("ValidName")
	}
}

func TestService(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close() //nolint:errcheck
	s := &Service{Store: st}
	c, err := s.Save(ctx, 0, Input{Name: "nginx", Files: []File{{Path: "default.conf", Content: []byte("server {}")}}}, "admin")
	if err != nil || len(c.Files) != 1 || c.Files[0].Size != 9 || c.CreatedBy != "admin" {
		t.Fatalf("create = %+v, %v", c, err)
	}
	if _, err := s.Save(ctx, 0, Input{Name: "nginx", Files: []File{{Path: "a"}}}, ""); !errdefs.IsAlreadyExists(err) {
		t.Fatalf("duplicate = %v", err)
	}
	c, err = s.Save(ctx, c.ID, Input{Name: "nginx", Description: "proxy", Files: []File{{Path: "conf.d/a.conf", Content: []byte("a")}}}, "")
	if err != nil || c.Description != "proxy" || len(c.Files) != 1 || c.Files[0].Path != "conf.d/a.conf" {
		t.Fatalf("update = %+v, %v", c, err)
	}
	_, files, err := s.Get(ctx, c.ID)
	if err != nil || string(files[0].Content) != "a" {
		t.Fatalf("get = %+v, %v", files, err)
	}
	if _, err := s.Save(ctx, 999, Input{Name: "x", Files: []File{{Path: "a"}}}, ""); !errdefs.IsNotFound(err) {
		t.Fatalf("update missing = %v", err)
	}
	if err := s.Delete(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.List(ctx); len(list) != 0 {
		t.Fatalf("list after delete = %+v", list)
	}
}

func TestDirWrite(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o077))
	base := filepath.Join(t.TempDir(), "configs")
	d := Dir{Path: base}
	v, err := d.Write("app", []File{
		{Path: "app.conf", Content: []byte("v1")},
		{Path: "old/stale.conf", Content: []byte("x")},
		{Path: "secret", Content: []byte("s"), Mode: 0o600},
	})
	if err != nil || len(v.Files) != 3 || v.Path != filepath.Join(base, "app") {
		t.Fatalf("write = %+v, %v", v, err)
	}
	for _, dir := range []string{"app", "app/old"} {
		if fi, _ := os.Stat(filepath.Join(base, dir)); fi == nil || fi.Mode().Perm() != 0o755 {
			t.Errorf("%s: %v", dir, fi)
		}
	}
	fi, _ := os.Stat(filepath.Join(base, "app", "secret"))
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", fi.Mode())
	}
	before, _ := os.Stat(filepath.Join(base, "app", "app.conf"))

	// In place: the same file gets the new content; files and directories no longer in the
	// config go.
	v, err = d.Write("app", []File{{Path: "app.conf", Content: []byte("v2")}})
	if err != nil || len(v.Files) != 1 {
		t.Fatalf("rewrite = %+v, %v", v, err)
	}
	after, _ := os.Stat(filepath.Join(base, "app", "app.conf"))
	if !os.SameFile(before, after) {
		t.Error("the file was replaced instead of rewritten in place")
	}
	if b, _ := os.ReadFile(filepath.Join(base, "app", "app.conf")); string(b) != "v2" {
		t.Errorf("content = %q", b)
	}
	if _, err := os.Stat(filepath.Join(base, "app", "old")); !os.IsNotExist(err) {
		t.Errorf("stale directory kept: %v", err)
	}

	// A symlink planted in the directory cannot lead writes out of it.
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(base, "app", "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write("app", []File{{Path: "app.conf"}, {Path: "link/evil", Content: []byte("x")}}); err == nil {
		t.Fatal("wrote through a symlink")
	}
	if _, err := os.Stat(filepath.Join(outside, "evil")); !os.IsNotExist(err) {
		t.Fatalf("file outside the directory: %v", err)
	}

	list, err := d.List()
	if err != nil || len(list) != 1 || list[0].Name != "app" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if err := d.Remove("app"); err != nil {
		t.Fatal(err)
	}
	if err := d.Remove("app"); !errdefs.IsNotFound(err) {
		t.Fatalf("remove twice = %v", err)
	}
	if err := d.Remove("../x"); !errdefs.IsInvalidArgument(err) || !strings.Contains(err.Error(), "config name") {
		t.Fatalf("remove bad name = %v", err)
	}
}
