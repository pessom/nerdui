// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

// Package privileged finds the options of containers and compose services that give a
// container power over its host (#81, ADR-0078): privileged mode, the host's network, PID or
// IPC namespace, dangerous capabilities, devices, bind mounts of system paths and turning off
// AppArmor or seccomp. Deploying them needs containers:privileged, unless the same options
// already run.
package privileged

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
)

// Findings are the dangerous options of one container, as short stable descriptions such as
// "privileged", "network host", "capability SYS_ADMIN", "device /dev/kmsg", "bind mount /etc".
type Findings []string

// dangerousCaps are capabilities that let a container leave its confinement or change the
// host; others (NET_BIND_SERVICE, CHOWN…) are not reported.
var dangerousCaps = []string{
	"ALL", "SYS_ADMIN", "SYS_MODULE", "SYS_PTRACE", "SYS_RAWIO", "SYS_BOOT", "SYS_TIME",
	"DAC_READ_SEARCH", "NET_ADMIN", "BPF", "PERFMON", "MAC_ADMIN", "MAC_OVERRIDE", "SYSLOG",
}

// SystemPaths are host paths whose bind mounts are dangerous, with what lies below them and
// their parents ("/var" holds /var/lib/containerd). Callers add nerdui's and containerd's data.
var SystemPaths = []string{
	"/etc", "/root", "/boot", "/proc", "/sys", "/dev", "/usr", "/bin", "/sbin", "/lib", "/lib32",
	"/lib64", "/run", "/var/run", "/var/lib/containerd", "/var/lib/nerdctl", "/var/lib/nerdui",
	"/var/lib/buildkit", "/var/lib/cni", "/opt/cni", "/etc/cni",
}

// Checker finds dangerous options.
type Checker struct {
	// Paths are the system paths (SystemPaths and the data directories of the host).
	Paths []string
}

func (c Checker) add(f *Findings, s string) {
	if !slices.Contains(*f, s) {
		*f = append(*f, s)
	}
}

// systemPath reports whether a bind mount of src exposes a system path. Paths under allowed
// (e.g. a stack's own directory) are fine.
func (c Checker) systemPath(src string, allowed ...string) bool {
	if src == "" || !filepath.IsAbs(src) {
		return false
	}
	src = filepath.Clean(src)
	if src == "/" {
		return true
	}
	for _, a := range allowed {
		if a != "" && within(src, filepath.Clean(a)) {
			return false
		}
	}
	for _, p := range c.Paths {
		if p == "" || !filepath.IsAbs(p) {
			continue
		}
		if p = filepath.Clean(p); within(src, p) || within(p, src) {
			return true
		}
	}
	return false
}

// within reports whether p is dir or below it.
func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

func (c Checker) caps(f *Findings, add []string) {
	for _, cp := range add {
		name := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(cp)), "CAP_")
		if slices.Contains(dangerousCaps, name) {
			c.add(f, "capability "+name)
		}
	}
}

func (c Checker) namespaces(f *Findings, network, pid, ipc string) {
	if network == "host" {
		c.add(f, "network host")
	}
	if pid == "host" {
		c.add(f, "pid host")
	}
	if ipc == "host" {
		c.add(f, "ipc host")
	}
}

// Mount is a mount of a container.
type Mount struct {
	Type   string // bind, volume, tmpfs…
	Source string
}

// Options are the settings of a container that matter here, from any source.
type Options struct {
	Privileged        bool
	Network, PID, IPC string
	CapAdd            []string
	Devices           []string // host paths
	Mounts            []Mount
	SecurityOpt       []string
	// Allowed are host directories bind mounts may use freely, e.g. the stack's own directory.
	Allowed []string
}

// Find returns the dangerous options of a container.
func (c Checker) Find(o Options) Findings {
	f := Findings{}
	if o.Privileged {
		c.add(&f, "privileged")
	}
	c.namespaces(&f, o.Network, o.PID, o.IPC)
	c.caps(&f, o.CapAdd)
	for _, d := range o.Devices {
		host, _, _ := strings.Cut(d, ":")
		if host != "" {
			c.add(&f, "device "+host)
		}
	}
	for _, m := range o.Mounts {
		if m.Type == "bind" && c.systemPath(m.Source, o.Allowed...) {
			c.add(&f, "bind mount "+filepath.Clean(m.Source))
		}
	}
	for _, s := range o.SecurityOpt {
		k, v, _ := strings.Cut(strings.ReplaceAll(s, ":", "="), "=")
		if (k == "apparmor" || k == "seccomp") && v == "unconfined" {
			c.add(&f, k+" unconfined")
		}
	}
	return f
}

// Service returns the options of a compose service; dir is the project's directory, whose
// files bind mounts may use.
func Service(svc types.ServiceConfig, dir string) Options {
	o := Options{
		Privileged: svc.Privileged, Network: svc.NetworkMode, PID: svc.Pid, IPC: svc.Ipc,
		CapAdd: svc.CapAdd, SecurityOpt: svc.SecurityOpt, Allowed: []string{dir},
	}
	for _, d := range svc.Devices {
		o.Devices = append(o.Devices, d.Source)
	}
	for _, v := range svc.Volumes {
		o.Mounts = append(o.Mounts, Mount{Type: v.Type, Source: v.Source})
	}
	return o
}

// Missing returns the findings of want that have does not have.
func Missing(want, have Findings) Findings {
	var out Findings
	for _, w := range want {
		if !slices.Contains(have, w) {
			out = append(out, w)
		}
	}
	return out
}
