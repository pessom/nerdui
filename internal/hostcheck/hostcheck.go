// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

// Package hostcheck finds host settings known to break containers, so that the UI can explain
// a failure the runtime does not report (ADR-0060).
package hostcheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Warning is the code of a host problem; the UI words it and links the documentation.
type Warning string

// AppArmorSignals: AppArmor on Linux 7 with
// kernel.apparmor_restrict_unprivileged_unconfined=1 (Ubuntu 26.04) denies signals between the
// processes of a container. Programs that switch user from Go (gosu, the entrypoint of the
// MySQL, MariaDB, PostgreSQL and many other images) then spin at 100% CPU and never start.
// nerdctl 2.4.3 fixes its nerdctl-default profile; the warning stays until that profile is in
// the kernel.
const AppArmorSignals Warning = "apparmor_signals"

// profileName is the AppArmor profile nerdctl (and nerdui through its packages) gives
// containers. It is loaded into the kernel by the first container start and kept until the
// host reboots or it is unloaded: upgrading nerdctl does not replace it.
const profileName = "nerdctl-default"

// Paths are the procfs and sysfs mounts; empty means /proc and /sys.
type Paths struct {
	Proc string
	Sys  string
}

// Nerdctl is the host's nerdctl binary as found by the compatibility check.
type Nerdctl struct {
	// Path is the configured binary, a name looked up in PATH or an absolute path.
	Path string
	// Version is its version, e.g. "2.4.3"; empty when unknown.
	Version string
}

// Check returns the warnings for the host; none when the files cannot be read (not Linux).
func Check(p Paths, n Nerdctl) []Warning {
	if p.Proc == "" {
		p.Proc = "/proc"
	}
	if p.Sys == "" {
		p.Sys = "/sys"
	}
	var out []Warning
	if appArmorSignals(p) && !profileFixed(p, n) {
		out = append(out, AppArmorSignals)
	}
	return out
}

func appArmorSignals(p Paths) bool {
	return read(p.Sys, "module/apparmor/parameters/enabled") == "Y" &&
		read(p.Proc, "sys/kernel/apparmor_restrict_unprivileged_unconfined") == "1" &&
		kernelMajor(read(p.Proc, "sys/kernel/osrelease")) >= 7
}

// profileFixed reports whether the kernel has, or will load, a nerdctl-default profile that
// allows signals inside the container: nerdctl is 2.4.3 or later, and the profile was not
// loaded before this nerdctl was installed (an older one would still be in force). The
// profile's text cannot be read back from the kernel, so its load time stands in for it.
func profileFixed(p Paths, n Nerdctl) bool {
	if !nerdctlFixed(n.Version) {
		return false
	}
	loaded, ok := profileLoadedAt(p)
	if !ok {
		return true // the next container start loads the current profile
	}
	installed, ok := installedAt(n.Path)
	if !ok {
		return false
	}
	return !loaded.Before(installed)
}

var versionRe = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)`)

// nerdctlFixed reports whether nerdctl's own profile allows the signals: 2.4.3 and later.
// No 2.3 release has the fix.
func nerdctlFixed(version string) bool {
	m := versionRe.FindStringSubmatch(strings.TrimSpace(version))
	if m == nil {
		return false
	}
	v := [3]int{}
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	switch {
	case v[0] != 2:
		return v[0] > 2
	case v[1] != 4:
		return v[1] > 4
	default:
		return v[2] >= 3
	}
}

// profileLoadedAt returns when nerdctl-default was loaded: the time of its directory in the
// AppArmor policy tree, created by the load. The earliest one counts when several are listed.
func profileLoadedAt(p Paths) (time.Time, bool) {
	dirs, _ := filepath.Glob(filepath.Join(p.Sys, "kernel/security/apparmor/policy/profiles", profileName+".*"))
	var first time.Time
	for _, d := range dirs {
		fi, err := os.Stat(d)
		if err != nil {
			continue
		}
		if first.IsZero() || fi.ModTime().Before(first) {
			first = fi.ModTime()
		}
	}
	return first, !first.IsZero()
}

// installedAt returns when the nerdctl binary was put in place: the later of its modification
// and change times (an archive keeps the build time as mtime; ctime is the extraction).
func installedAt(path string) (time.Time, bool) {
	if path == "" {
		return time.Time{}, false
	}
	bin, err := exec.LookPath(path)
	if err != nil {
		return time.Time{}, false
	}
	fi, err := os.Stat(bin)
	if err != nil {
		return time.Time{}, false
	}
	t := fi.ModTime()
	if c := changeTime(fi); c.After(t) {
		t = c
	}
	return t, true
}

// read returns a file's trimmed content, or "" when it cannot be read.
func read(root, name string) string {
	b, err := os.ReadFile(filepath.Join(root, name)) //nolint:gosec // G304: root is the configured procfs or sysfs mount
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// kernelMajor returns 7 for "7.0.0-1017-gcp"; 0 when it cannot be parsed.
func kernelMajor(release string) int {
	major, _, _ := strings.Cut(release, ".")
	n, err := strconv.Atoi(major)
	if err != nil {
		return 0
	}
	return n
}
