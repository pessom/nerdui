// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package deploypolicy

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/privileged"
	"github.com/pessom/nerdui/internal/runtime"
)

// Options that give power over the host (#81, ADR-0078). Deploying them needs
// containers:privileged; without it, a deployment may only keep the options that already run:
// a recreated container those of the one it replaces, a stack those of its running containers
// of the same service. That lets automatic deploys and updates go on while a commit that adds
// such an option waits for someone with the permission.

type privilegedKey struct{}

// WithPrivileged marks ctx as coming from a caller with containers:privileged.
func WithPrivileged(ctx context.Context) context.Context {
	return context.WithValue(ctx, privilegedKey{}, true)
}

// Privileged reports whether ctx comes from a caller with containers:privileged.
func Privileged(ctx context.Context) bool {
	v, _ := ctx.Value(privilegedKey{}).(bool)
	return v
}

// finding is a dangerous option of a container or service.
type finding struct {
	what    string // "" for a single container, else the service
	options privileged.Findings
}

func (f finding) String() string {
	s := strings.Join(f.options, ", ")
	if f.what != "" {
		return f.what + ": " + s
	}
	return s
}

func checkPrivileged(ctx context.Context, e Effective, chk privileged.Checker, d runtime.Deployment) error {
	want, err := wanted(ctx, chk, d)
	if err != nil || len(want) == 0 {
		return err
	}
	if e.ForbidPrivileged {
		return fmt.Errorf("%w: options that give power over the host are turned off on this environment (%s)",
			errdefs.ErrPermissionDenied, join(want))
	}
	if Privileged(ctx) {
		return nil
	}
	missing, err := notRunning(ctx, chk, d, want)
	if err != nil || len(missing) == 0 {
		return err
	}
	return fmt.Errorf("%w: deploying %s needs the containers:privileged permission, as these options give "+
		"power over the host; automatic deploys and callers without it may only keep such options that already run",
		errdefs.ErrPermissionDenied, join(missing))
}

func join(fs []finding) string {
	s := make([]string, len(fs))
	for i, f := range fs {
		s[i] = f.String()
	}
	return strings.Join(s, "; ")
}

// wanted returns the dangerous options a deployment asks for.
func wanted(_ context.Context, chk privileged.Checker, d runtime.Deployment) ([]finding, error) {
	var out []finding
	if d.Container != nil {
		if f := chk.Find(runtime.SpecOptions(*d.Container)); len(f) > 0 {
			out = append(out, finding{options: f})
		}
	}
	if p := d.Project; p != nil {
		for _, name := range p.ServiceNames() {
			if len(d.Services) > 0 && !slices.Contains(d.Services, name) {
				continue
			}
			if f := chk.Find(privileged.Service(p.Services[name], p.WorkingDir)); len(f) > 0 {
				out = append(out, finding{what: "service " + name, options: f})
			}
		}
	}
	return out, nil
}

// notRunning returns the dangerous options of want that do not run already.
func notRunning(ctx context.Context, chk privileged.Checker, d runtime.Deployment, want []finding) ([]finding, error) {
	var out []finding
	if d.Container != nil {
		var have privileged.Findings
		if d.Previous != nil {
			have = chk.Find(runtime.SpecOptions(*d.Previous))
		}
		if m := privileged.Missing(want[0].options, have); len(m) > 0 {
			out = append(out, finding{options: m})
		}
		return out, nil
	}
	var running map[string][]privileged.Options
	if d.Running != nil {
		var err error
		if running, err = d.Running(ctx); err != nil {
			return nil, fmt.Errorf("containers of the stack: %w", err)
		}
	}
	for _, w := range want {
		svc := strings.TrimPrefix(w.what, "service ")
		var have privileged.Findings
		for _, o := range running[svc] {
			o.Allowed = []string{d.Project.WorkingDir}
			have = append(have, chk.Find(o)...)
		}
		if m := privileged.Missing(w.options, have); len(m) > 0 {
			out = append(out, finding{what: w.what, options: m})
		}
	}
	return out, nil
}
