// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"

	nconfig "github.com/containerd/nerdctl/v2/pkg/config"

	"github.com/pessom/nerdui/internal/config"
	"github.com/pessom/nerdui/internal/hostroot"
)

func TestContainerMounts(t *testing.T) {
	cfg := config.Default()
	cfg.StacksDir = "/srv/stacks"
	cfg.StacksScanDirs = []string{"/opt/compose"}
	ncfg := nconfig.New()
	required := func(local bool) map[string]bool {
		out := map[string]bool{}
		for _, m := range containerMounts(cfg, ncfg, local) {
			out[m.Path] = m.Required
		}
		return out
	}

	remote := required(false)
	if len(remote) != 3 || !remote[cfg.DataDir] || !remote["/srv/stacks"] || remote["/opt/compose"] {
		t.Fatalf("without the local environment: %v", remote)
	}
	local := required(true)
	for _, p := range []string{cfg.DataDir, "/run/containerd", ncfg.DataRoot, ncfg.CNINetConfPath} {
		if !local[p] {
			t.Errorf("%s is not required: %v", p, local)
		}
	}
	for _, p := range []string{"/var/lib/cni", "/var/lib/containerd"} {
		if req, ok := local[p]; !ok || req {
			t.Errorf("%s: listed %v, required %v", p, ok, req)
		}
	}
	// buildctl, CNI plugins and nerdctl.toml are used through the host root, not mounted.
	for _, p := range []string{"/etc/nerdctl", ncfg.CNIPath, "/run/buildkit", "/run/systemd", "/run/dbus"} {
		if _, ok := local[p]; ok {
			t.Errorf("%s is listed", p)
		}
	}

	// The stacks directory inside the data directory is covered by it.
	cfg.StacksDir = ""
	if _, ok := required(false)[cfg.EffectiveStacksDir()]; ok {
		t.Fatal("the default stacks directory is listed apart")
	}
}

func TestCheckContainer(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	t.Cleanup(func() { hostroot.Set("") })
	cfg := config.Default()
	if err := checkContainer(logger, cfg, true); err != nil || hostroot.Dir() != "" {
		t.Fatalf("on the host: %v, root %q", err, hostroot.Dir())
	}
	// The container's own root is not the host's: --pid=host is missing.
	cfg.HostRoot = "/"
	if err := checkContainer(logger, cfg, true); err == nil {
		t.Fatal("own root accepted")
	}
	// A fake host without nerdui's data directory.
	cfg.HostRoot = t.TempDir()
	cfg.DataDir = t.TempDir()
	if err := checkContainer(logger, cfg, false); err == nil {
		t.Fatal("missing data directory accepted")
	}
}

// The images link the host programs nerdui runs instead (#145).
func TestDockerfileLinksHostPrograms(t *testing.T) {
	for _, name := range []string{"../../Dockerfile", "../../Dockerfile.goreleaser"} {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		start := strings.Index(s, "for p in ")
		end := strings.Index(s, "; do ln -s /usr/local/bin/nerdui /links/sbin/$p")
		if start < 0 || end < start {
			t.Fatalf("%s: no links of host programs", name)
		}
		got := strings.Fields(strings.ReplaceAll(s[start+len("for p in "):end], "\\", " "))
		if !slices.Equal(got, hostroot.Programs) {
			t.Errorf("%s links %v, hostroot.Programs is %v", name, got, hostroot.Programs)
		}
		if !strings.Contains(s, "ln -s /usr/local/bin/nerdui /links/bin/sh") || !strings.Contains(s, "ENV NERDUI_HOST_ROOT=/proc/1/root") {
			t.Errorf("%s: no sh link or host root", name)
		}
	}
}
