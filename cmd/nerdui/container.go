// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	nconfig "github.com/containerd/nerdctl/v2/pkg/config"

	"github.com/pessom/nerdui/internal/config"
	"github.com/pessom/nerdui/internal/hostroot"
	"github.com/pessom/nerdui/internal/runtime"
)

// checkContainer sets the host root and, when nerdui runs in a container (--host-root), checks
// that the host paths it uses are mounted at the same paths (#145, ADR-0084). Missing required
// mounts stop the start with the list of them; the others are logged.
func checkContainer(logger *slog.Logger, cfg config.Config, local bool) error {
	hostroot.Set(cfg.HostRoot)
	if cfg.HostRoot == "" {
		return nil
	}
	// The nerdctl binary runs in the container: it reads the host's nerdctl.toml, also in the
	// healthcheck timers it creates on the host, where the path leads to the same file.
	if path, file := runtime.NerdctlTOML(); path != file {
		if _, err := os.Stat(file); err == nil {
			if err := os.Setenv("NERDCTL_TOML", file); err != nil {
				return err
			}
		}
	}
	ncfg, _, _ := runtime.LoadNerdctlConfig() // the host's; read again at start, with its warning
	problems, err := hostroot.Check(containerMounts(cfg, ncfg, local))
	if err != nil {
		return fmt.Errorf("--host-root %s: %w", cfg.HostRoot, err)
	}
	for _, p := range problems {
		if !p.Mount.Required {
			logger.Warn("host path not available in the container", "path", p.Mount.Path, "used_for", p.Mount.Why, "problem", p.Reason)
		}
	}
	if err := hostroot.Required(problems); err != nil {
		return err
	}
	// What nerdctl runs or connects to on the host: its CNI plugins (network create checks them;
	// the hooks run them on the host from the same path) and systemd for healthcheck timers.
	if local {
		for _, p := range []string{ncfg.CNIPath, "/run/systemd", "/run/dbus", "/var/run/dbus"} {
			made, err := hostroot.Link(p)
			if err != nil {
				return fmt.Errorf("link the host's %s: %w", p, err)
			}
			if made {
				logger.Info("linked a host path into the container", "path", p, "target", hostroot.Path(p))
			}
		}
	}
	logger.Info("running in a container", "host_root", cfg.HostRoot)
	return nil
}

// containerMounts lists the host paths nerdui uses; local is false for a server without the
// local environment, which needs its data only.
func containerMounts(cfg config.Config, ncfg *nconfig.Config, local bool) []hostroot.Mount {
	out := []hostroot.Mount{
		{Path: cfg.DataDir, Why: "nerdui data; stacks are bind-mounted from it", Required: true},
	}
	if s := cfg.EffectiveStacksDir(); !within(cfg.DataDir, s) {
		out = append(out, hostroot.Mount{Path: s, Why: "stacks directory", Required: true})
	}
	for _, d := range cfg.StacksScanDirs {
		out = append(out, hostroot.Mount{Path: d, Why: "scanned for compose projects"})
	}
	if !local {
		return out
	}
	// buildctl, CNI plugins, systemd and nerdctl.toml are used through the host root (links,
	// chroot, NERDCTL_TOML); the paths below are mounted from, so they must be mounts.
	return append(out,
		hostroot.Mount{Path: filepath.Dir(strings.TrimPrefix(cfg.ContainerdAddress, "unix://")), Why: "containerd socket", Required: true},
		hostroot.Mount{Path: nerdctlBinary(cfg.NerdctlPath), Why: "nerdctl binary, recorded by containers for hooks and logging (ADR-0003)", Required: true},
		hostroot.Mount{Path: ncfg.DataRoot, Why: "nerdctl state: names, logs, volumes", Required: true},
		hostroot.Mount{Path: ncfg.CNINetConfPath, Why: "CNI network configs", Required: true},
		hostroot.Mount{Path: "/var/lib/cni", Why: "CNI IP addresses"},
		hostroot.Mount{Path: "/var/lib/containerd", Why: "containerd state"},
		hostroot.Mount{Path: dockerConfigDir(), Why: "registry logins shared with nerdctl login"},
	)
}

// nerdctlBinary is the absolute path of the nerdctl binary: in the container, or else on the
// host, where the check then reports it as not mounted.
func nerdctlBinary(p string) string {
	if lp, err := exec.LookPath(p); err == nil {
		if abs, err := filepath.Abs(lp); err == nil {
			return abs
		}
	}
	if hp, err := hostroot.LookPath(p); err == nil {
		return hp
	}
	return p
}

// dockerConfigDir is where nerdctl keeps registry logins.
func dockerConfigDir() string {
	if d := os.Getenv("DOCKER_CONFIG"); d != "" {
		return d
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".docker")
	}
	return ""
}

// within reports whether p is dir or inside it.
func within(dir, p string) bool {
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(p))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}
