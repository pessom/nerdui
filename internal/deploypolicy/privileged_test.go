// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package deploypolicy

import (
	"context"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/privileged"
	"github.com/pessom/nerdui/internal/runtime"
)

func TestPrivileged(t *testing.T) {
	ctx := context.Background()
	s := newService(t, false)
	guard := s.Guard(func() string { return "local" }, privileged.Checker{Paths: privileged.SystemPaths})
	allowed := WithPrivileged(ctx)
	if Privileged(ctx) || !Privileged(allowed) {
		t.Fatal("marker")
	}
	denied := func(name string, err error, want string) {
		t.Helper()
		if !errdefs.IsPermissionDenied(err) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v (want %q)", name, err, want)
		}
	}

	plain := runtime.CreateSpec{Image: "nginx", Mounts: []runtime.MountSpec{{Type: "bind", Source: "/srv/www"}}}
	priv := runtime.CreateSpec{Image: "nginx", Privileged: true, Network: "host"}
	if err := guard(ctx, runtime.Deployment{Container: &plain}); err != nil {
		t.Fatalf("plain: %v", err)
	}
	denied("privileged without the permission", guard(ctx, runtime.Deployment{Container: &priv}), "deploying privileged, network host needs")
	if err := guard(allowed, runtime.Deployment{Container: &priv}); err != nil {
		t.Fatalf("with the permission: %v", err)
	}
	// Recreating keeps what ran (image updates); adding an option needs the permission.
	if err := guard(ctx, runtime.Deployment{Container: &priv, Previous: &priv}); err != nil {
		t.Fatalf("same options: %v", err)
	}
	more := priv
	more.Devices = []string{"/dev/kmsg"}
	denied("a new device", guard(ctx, runtime.Deployment{Container: &more, Previous: &priv}), "deploying device /dev/kmsg needs")

	// Stacks: compared with the running containers of each service.
	project := &types.Project{WorkingDir: "/stacks/app", Services: types.Services{
		"web": {Name: "web", Image: "nginx", Volumes: []types.ServiceVolumeConfig{{Type: "bind", Source: "/stacks/app/html"}}},
		"agent": {Name: "agent", Image: "agent", Privileged: true,
			Volumes: []types.ServiceVolumeConfig{{Type: "bind", Source: "/var/run/containerd/containerd.sock"}}},
	}}
	running := map[string][]privileged.Options{}
	d := runtime.Deployment{Project: project, Running: func(context.Context) (map[string][]privileged.Options, error) { return running, nil }}
	denied("a new privileged service", guard(ctx, d), "deploying service agent: privileged, bind mount /var/run/containerd/containerd.sock needs")
	running["agent"] = []privileged.Options{{Privileged: true, Mounts: []privileged.Mount{{Type: "bind", Source: "/var/run/containerd/containerd.sock"}}}}
	if err := guard(ctx, d); err != nil {
		t.Fatalf("already running: %v", err)
	}
	running["agent"] = []privileged.Options{{Privileged: true}}
	denied("a new mount", guard(ctx, d), "service agent: bind mount")
	only := d
	only.Services = []string{"web"}
	if err := guard(ctx, only); err != nil {
		t.Fatalf("web only: %v", err)
	}

	// Turned off on the environment: even with the permission.
	if _, err := s.SetOverride(ctx, "local", Override{ForbidPrivileged: true}); err != nil {
		t.Fatal(err)
	}
	denied("forbidden", guard(allowed, runtime.Deployment{Container: &priv}), "turned off on this environment")
	if err := guard(allowed, runtime.Deployment{Container: &plain}); err != nil {
		t.Fatalf("plain on a forbidding environment: %v", err)
	}
}
