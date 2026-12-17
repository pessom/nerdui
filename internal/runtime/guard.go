// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package runtime

import (
	"context"
	"slices"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/containerd/nerdctl/v2/pkg/inspecttypes/dockercompat"

	"github.com/pessom/nerdui/internal/privileged"
)

// Deployment is what an operation is about to run on the host, for the guard set with
// WithGuard: the images it pulls or runs, and the containers or compose services it creates.
type Deployment struct {
	// Images are the references pulled or run.
	Images []string
	// Container is the container created (or recreated), if any; Previous is the one it
	// replaces.
	Container *CreateSpec
	Previous  *CreateSpec
	// Project is the compose project deployed (up), if any; Services limits it.
	Project  *types.Project
	Services []string
	// Running returns the options of the project's containers that exist now, by service.
	Running func(ctx context.Context) (map[string][]privileged.Options, error)
}

// Guard decides whether a deployment may run (image policies #95, privileged options #81,
// ADR-0077); an error stops it.
type Guard func(ctx context.Context, d Deployment) error

// WithGuard sets the check run before images are pulled and containers or stacks are created.
func WithGuard(g Guard) Option {
	return func(c *Client) { c.guard = g }
}

func (c *Client) check(ctx context.Context, d Deployment) error {
	if c == nil || c.guard == nil {
		return nil
	}
	return c.guard(ctx, d)
}

// ProjectImages returns the images of the services of p (only those in services, when given)
// that are not built from a context: built images come from the host.
func ProjectImages(p *types.Project, services []string) []string {
	var out []string
	for _, name := range p.ServiceNames() {
		if len(services) > 0 && !slices.Contains(services, name) {
			continue
		}
		svc := p.Services[name]
		if svc.Build != nil || svc.Image == "" {
			continue
		}
		if !slices.Contains(out, svc.Image) {
			out = append(out, svc.Image)
		}
	}
	return out
}

// checkCompose loads the project of a stack as `nerdctl compose` will and runs the guard on
// the services an up or a pull deploys.
func (cc clientCompose) checkCompose(ctx context.Context, namespace, project, dir, op string, opts ComposeOptions, vars map[string]string) error {
	if cc.c.guard == nil || (op != ComposeUp && op != ComposePull) {
		return nil
	}
	p, err := loadProject(ctx, project, dir, dir, withVars(vars))
	if err != nil {
		return err
	}
	d := Deployment{Images: ProjectImages(p, opts.Services), Services: opts.Services}
	if op == ComposeUp {
		d.Project = p
		d.Running = func(ctx context.Context) (map[string][]privileged.Options, error) {
			return cc.c.projectOptions(ctx, namespace, project)
		}
	}
	return cc.c.check(ctx, d)
}

// projectOptions returns the options of the containers of a compose project, by service, as
// `nerdctl inspect` reports them.
func (c *Client) projectOptions(ctx context.Context, namespace, project string) (map[string][]privileged.Options, error) {
	list, err := c.Containers().List(ctx, namespace)
	if err != nil {
		return nil, err
	}
	out := map[string][]privileged.Options{}
	for _, ctr := range list {
		if ctr.Compose == nil || ctr.Compose.Project != project {
			continue
		}
		raw, err := c.Containers().Inspect(ctx, namespace, ctr.ID, false)
		if err != nil {
			return nil, err
		}
		if ci, ok := raw.(*dockercompat.Container); ok {
			out[ctr.Compose.Service] = append(out[ctr.Compose.Service], InspectOptions(ci))
		}
	}
	return out, nil
}

// InspectOptions returns the options of an inspected container that matter to #81.
func InspectOptions(c *dockercompat.Container) privileged.Options {
	var o privileged.Options
	if hc := c.HostConfig; hc != nil {
		o.Privileged, o.Network, o.PID, o.IPC = hc.Privileged, hc.NetworkMode, hc.PidMode, hc.IpcMode
		o.CapAdd = hc.CapAdd
		for _, d := range hc.Devices {
			o.Devices = append(o.Devices, d.PathOnHost)
		}
	}
	for _, m := range c.Mounts {
		o.Mounts = append(o.Mounts, privileged.Mount{Type: m.Type, Source: m.Source})
	}
	return o
}

// SpecOptions returns the options of a container spec that matter to #81.
func SpecOptions(s CreateSpec) privileged.Options {
	o := privileged.Options{Privileged: s.Privileged, Network: s.Network, CapAdd: s.CapAdd, Devices: s.Devices}
	for _, m := range s.Mounts {
		o.Mounts = append(o.Mounts, privileged.Mount{Type: m.Type, Source: m.Source})
	}
	return o
}
