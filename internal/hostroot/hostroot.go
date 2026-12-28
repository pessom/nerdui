// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

// Package hostroot runs programs of the host when nerdui itself runs in a container (#145,
// ADR-0084). The image has no shell or host tools; with --pid=host the host's root
// filesystem is visible at /proc/1/root, and host programs run chrooted there.
package hostroot

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// EnvName is the environment variable of the host root (--host-root). The image sets it.
const EnvName = "NERDUI_HOST_ROOT"

// Programs are the host programs nerdctl runs that the image has as links to nerdui, which
// runs the host's program instead (#145): healthcheck timers, builds, port forwarding,
// AppArmor profiles and the journald log driver. Keep in sync with the links of Dockerfile
// and Dockerfile.goreleaser.
var Programs = []string{
	"systemd-run", "systemctl", "journalctl",
	"buildctl",
	"iptables", "iptables-save", "iptables-restore",
	"ip6tables", "ip6tables-save", "ip6tables-restore",
	"apparmor_parser",
}

// SearchPath is where host programs are looked for, like the PATH of the host shell.
const SearchPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

var (
	mu   sync.RWMutex
	root string
)

// Set configures the directory where the host's root filesystem is visible; empty means
// nerdui runs on the host itself.
func Set(dir string) {
	mu.Lock()
	defer mu.Unlock()
	root = ""
	if dir != "" {
		root = filepath.Clean(dir)
	}
}

// Dir returns the host root; empty when nerdui runs on the host.
func Dir() string {
	mu.RLock()
	defer mu.RUnlock()
	return root
}

// Path returns where the host path p is seen by nerdui.
func Path(p string) string {
	if r := Dir(); r != "" {
		return filepath.Join(r, p)
	}
	return p
}

// LookPath finds a program of the host and returns its path on the host. Without a host
// root it is exec.LookPath.
func LookPath(name string) (string, error) {
	r := Dir()
	if r == "" {
		return exec.LookPath(name)
	}
	if strings.Contains(name, "/") {
		if executable(name) {
			return name, nil
		}
		return "", fmt.Errorf("%s: %w", name, exec.ErrNotFound)
	}
	for _, dir := range filepath.SplitList(SearchPath) {
		if p := filepath.Join(dir, name); executable(p) {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s: %w", name, exec.ErrNotFound)
}

// executable reports whether the host path p is an executable file.
func executable(p string) bool {
	fi, err := Stat(p)
	return err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0
}

// maxLinks bounds the symbolic links followed by Resolve, like the kernel's limit.
const maxLinks = 40

// Resolve returns where nerdui sees the host path p, with its symbolic links followed inside
// the host root: through /proc/1/root an absolute link target would lead to the container's
// own root (/usr/sbin/iptables -> /etc/alternatives/iptables). Without a host root it is p.
func Resolve(p string) (string, error) {
	r := Dir()
	if r == "" {
		return p, nil
	}
	parts := strings.Split(filepath.Clean("/"+p), "/")
	cur, links := "/", 0
	for len(parts) > 0 {
		c := parts[0]
		parts = parts[1:]
		switch c {
		case "", ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, c)
		fi, err := os.Lstat(filepath.Join(r, next))
		if err != nil {
			return "", err
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			cur = next
			continue
		}
		if links++; links > maxLinks {
			return "", fmt.Errorf("%s: too many levels of symbolic links", p)
		}
		target, err := os.Readlink(filepath.Join(r, next))
		if err != nil {
			return "", err
		}
		if filepath.IsAbs(target) {
			cur = "/"
		}
		parts = append(strings.Split(target, "/"), parts...)
	}
	return filepath.Join(r, cur), nil
}

// Command is exec.CommandContext for a program of the host: it is looked up on the host and,
// with a host root, run chrooted into it.
func Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	p, err := LookPath(name)
	if err != nil {
		cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204: callers pass fixed programs
		cmd.Err = err
		return cmd
	}
	cmd := exec.CommandContext(ctx, p, args...) //nolint:gosec // G204: callers pass fixed programs
	Apply(cmd)
	return cmd
}

// Stat is os.Stat of a host path, its links followed on the host.
func Stat(p string) (fs.FileInfo, error) {
	rp, err := Resolve(p)
	if err != nil {
		return nil, err
	}
	return os.Stat(rp)
}

// ErrNotHost is returned when the host root is the container's own root: the container does
// not share the host's PID namespace.
var ErrNotHost = errors.New("the host root is the container's own root filesystem: run the container with --pid=host")
