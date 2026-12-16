// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package privileged

import (
	"slices"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
)

func TestFind(t *testing.T) {
	c := Checker{Paths: append(slices.Clone(SystemPaths), "/srv/nerdui")}
	got := c.Find(Options{
		Privileged: true, Network: "host", PID: "host", IPC: "shareable",
		CapAdd:  []string{"NET_BIND_SERVICE", "cap_sys_admin", "SYS_ADMIN", "net_admin"},
		Devices: []string{"/dev/kmsg:/dev/kmsg:rwm", "/dev/fuse"},
		Mounts: []Mount{
			{Type: "bind", Source: "/var/run/containerd/containerd.sock"},
			{Type: "bind", Source: "/var"}, // a parent of system paths
			{Type: "bind", Source: "/home/me/data"},
			{Type: "bind", Source: "/srv/nerdui/secret.key"},
			{Type: "bind", Source: "/srv/nerdui/stacks/web/data"}, // the stack's own directory
			{Type: "volume", Source: "etc"},
			{Type: "bind", Source: "/etc/../etc/"},
		},
		SecurityOpt: []string{"apparmor=unconfined", "seccomp:unconfined", "no-new-privileges=true", "label=disable"},
		Allowed:     []string{"/srv/nerdui/stacks/web"},
	})
	want := Findings{
		"privileged", "network host", "pid host", "capability SYS_ADMIN", "capability NET_ADMIN",
		"device /dev/kmsg", "device /dev/fuse", "bind mount /var/run/containerd/containerd.sock",
		"bind mount /var", "bind mount /srv/nerdui/secret.key", "bind mount /etc",
		"apparmor unconfined", "seccomp unconfined",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Find =\n%q\nwant\n%q", got, want)
	}
	if f := c.Find(Options{Mounts: []Mount{{Type: "bind", Source: "/"}}}); !slices.Equal(f, Findings{"bind mount /"}) {
		t.Fatalf("root: %q", f)
	}
	if f := c.Find(Options{Network: "bridge", CapAdd: []string{"CHOWN"}}); len(f) != 0 {
		t.Fatalf("harmless: %q", f)
	}
}

func TestService(t *testing.T) {
	svc := types.ServiceConfig{
		Privileged: true, NetworkMode: "host",
		Devices: []types.DeviceMapping{{Source: "/dev/ttyUSB0", Target: "/dev/ttyUSB0"}},
		Volumes: []types.ServiceVolumeConfig{
			{Type: "bind", Source: "/stacks/web/data"},
			{Type: "bind", Source: "/etc/passwd"},
		},
	}
	got := Checker{Paths: SystemPaths}.Find(Service(svc, "/stacks/web"))
	if want := (Findings{"privileged", "network host", "device /dev/ttyUSB0", "bind mount /etc/passwd"}); !slices.Equal(got, want) {
		t.Fatalf("Service = %q", got)
	}
}

func TestMissing(t *testing.T) {
	if m := Missing(Findings{"privileged", "network host"}, Findings{"network host"}); !slices.Equal(m, Findings{"privileged"}) {
		t.Fatalf("Missing = %q", m)
	}
	if m := Missing(Findings{"privileged"}, Findings{"privileged", "pid host"}); len(m) != 0 {
		t.Fatalf("Missing = %q", m)
	}
}
