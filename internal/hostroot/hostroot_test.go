// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build unix

package hostroot

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeHost makes a directory standing for the host root and sets it for the test.
func fakeHost(t *testing.T) string {
	t.Helper()
	r := t.TempDir()
	Set(r)
	t.Cleanup(func() { Set("") })
	return r
}

// hostPath puts the host path p into the fake host root: a hard link to the file target (the
// same file in both views, like a bind mount), or a directory.
func hostPath(t *testing.T, root, p, target string) {
	t.Helper()
	full := filepath.Join(root, p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if target == "" {
		if err := os.MkdirAll(full, 0o755); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := os.Link(target, full); err != nil {
		t.Fatal(err)
	}
}

func TestWithoutHostRoot(t *testing.T) {
	Set("")
	if Dir() != "" || Path("/etc") != "/etc" {
		t.Fatalf("Dir %q Path %q", Dir(), Path("/etc"))
	}
	cmd := exec.Command("true")
	Apply(cmd)
	if cmd.SysProcAttr != nil {
		t.Fatal("chroot without a host root")
	}
	if p, err := Check([]Mount{{Path: "/nonexistent", Required: true}}); err != nil || p != nil {
		t.Fatalf("Check = %v, %v", p, err)
	}
}

func TestLookPathAndCommand(t *testing.T) {
	r := fakeHost(t)
	if err := os.MkdirAll(filepath.Join(r, "usr/bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r, "usr/bin/tool"), []byte("#!/bin/sh\n"), 0o755); err != nil { //nolint:gosec // G306: an executable
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r, "usr/bin/data"), nil, 0o644); err != nil { //nolint:gosec // G306: test file
		t.Fatal(err)
	}
	if p, err := LookPath("tool"); err != nil || p != "/usr/bin/tool" {
		t.Fatalf("LookPath = %q, %v", p, err)
	}
	if p, err := LookPath("/usr/bin/tool"); err != nil || p != "/usr/bin/tool" {
		t.Fatalf("LookPath abs = %q, %v", p, err)
	}
	for _, name := range []string{"data", "missing", "/usr/bin/missing"} {
		if _, err := LookPath(name); !errors.Is(err, exec.ErrNotFound) {
			t.Fatalf("LookPath(%s) = %v", name, err)
		}
	}
	cmd := Command(context.Background(), "tool", "--version")
	if cmd.Err != nil || cmd.Path != "/usr/bin/tool" || cmd.SysProcAttr == nil || cmd.SysProcAttr.Chroot != r {
		t.Fatalf("Command = %q %v %+v", cmd.Path, cmd.Err, cmd.SysProcAttr)
	}
	if cmd := Command(context.Background(), "missing"); cmd.Err == nil || cmd.Run() == nil {
		t.Fatal("a missing host program runs")
	}
	if fi, err := Stat("/usr/bin/tool"); err != nil || fi.IsDir() {
		t.Fatalf("Stat = %v", err)
	}
}

func TestCheck(t *testing.T) {
	r := fakeHost(t)
	shared := filepath.Join(t.TempDir(), "shared") // mounted at the same path
	if err := os.WriteFile(shared, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()             // the host has another directory at this path
	missing := "/nonexistent-nerdui" // on the host only
	hostPath(t, r, shared, shared)
	hostPath(t, r, other, "")
	hostPath(t, r, missing, "")

	problems, err := Check([]Mount{
		{Path: shared, Why: "shared", Required: true},
		{Path: other, Why: "other", Required: true},
		{Path: missing, Why: "not mounted"},
		{Path: "/absent-on-host", Why: "optional, absent"},
		{Path: "/absent-required", Why: "required, absent", Required: true},
		{Path: ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range problems {
		got[p.Mount.Why] = p.Reason
	}
	want := map[string]string{
		"other":            "not the host's",
		"not mounted":      "not mounted into the container",
		"required, absent": "missing on the host",
	}
	if len(got) != len(want) {
		t.Fatalf("problems %v", got)
	}
	for why, reason := range want {
		if !strings.HasPrefix(got[why], reason) {
			t.Fatalf("%s: %q, want %q", why, got[why], reason)
		}
	}
	err = Required(problems)
	if err == nil || !strings.Contains(err.Error(), other) || !strings.Contains(err.Error(), "/absent-required") ||
		strings.Contains(err.Error(), missing) {
		t.Fatalf("Required = %v", err)
	}
	if Required(problems[:0]) != nil {
		t.Fatal("no problems, an error")
	}
}

func TestCheckOwnRoot(t *testing.T) {
	Set("/")
	t.Cleanup(func() { Set("") })
	if _, err := Check(nil); !errors.Is(err, ErrNotHost) {
		t.Fatalf("Check = %v", err)
	}
	Set("/nonexistent-root")
	if _, err := Check(nil); err == nil {
		t.Fatal("a missing host root is accepted")
	}
}

func TestLink(t *testing.T) {
	r := fakeHost(t)
	inside := t.TempDir()
	plugins := filepath.Join(inside, "usr/local/libexec/cni") // in the container: missing
	hostPath(t, r, plugins, "")
	if err := os.WriteFile(filepath.Join(r, plugins, "bridge"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	made, err := Link(plugins)
	if err != nil || !made {
		t.Fatalf("Link = %v, %v", made, err)
	}
	if b, err := os.ReadFile(filepath.Join(plugins, "bridge")); err != nil || string(b) != "x" {
		t.Fatalf("through the link: %q %v", b, err)
	}
	// Present in the container, absent on the host, relative or without a host root: no link.
	for _, p := range []string{plugins, filepath.Join(inside, "absent"), "relative/path", ""} {
		if made, err := Link(p); made || err != nil {
			t.Fatalf("Link(%q) = %v, %v", p, made, err)
		}
	}
	Set("")
	if made, _ := Link(filepath.Join(inside, "other")); made {
		t.Fatal("linked without a host root")
	}
}

// Absolute links of the host lead into the host root, not to the container's root.
func TestResolveHostLinks(t *testing.T) {
	r := fakeHost(t)
	for _, d := range []string{"usr/sbin", "etc/alternatives", "run/dbus"} {
		if err := os.MkdirAll(filepath.Join(r, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(r, "usr/sbin/iptables-nft"), nil, 0o755); err != nil { //nolint:gosec // G306: an executable
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		"usr/sbin/iptables":         "/etc/alternatives/iptables",
		"etc/alternatives/iptables": "/usr/sbin/iptables-nft",
		"var":                       "usr/../usr", // relative
		"loop":                      "/loop",
	} {
		if err := os.Symlink(target, filepath.Join(r, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/run", filepath.Join(r, "usr/run")); err != nil {
		t.Fatal(err)
	}

	if p, err := LookPath("iptables"); err != nil || p != "/usr/sbin/iptables" {
		t.Fatalf("LookPath = %q, %v", p, err)
	}
	if got, err := Resolve("/usr/sbin/iptables"); err != nil || got != filepath.Join(r, "usr/sbin/iptables-nft") {
		t.Fatalf("Resolve = %q, %v", got, err)
	}
	if got, err := Resolve("/var/run/dbus"); err != nil || got != filepath.Join(r, "run/dbus") {
		t.Fatalf("Resolve var/run = %q, %v", got, err)
	}
	if _, err := Resolve("/loop"); err == nil {
		t.Fatal("a link loop resolves")
	}
	if _, err := Resolve("/missing/x"); err == nil {
		t.Fatal("a missing path resolves")
	}
	Set("")
	if got, err := Resolve("/usr/sbin/iptables"); err != nil || got != "/usr/sbin/iptables" {
		t.Fatalf("without a host root: %q, %v", got, err)
	}
}
