// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package runtime

import (
	"context"
	"fmt"
	"sort"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/containerd/errdefs"
	"github.com/containerd/nerdctl/v2/pkg/identifiers"
)

// StackGraph is how a compose project's services relate (#32): the services they depend on,
// the networks they join and the volumes they mount. Keep in sync with api/openapi.yaml.
type StackGraph struct {
	Services []GraphService `json:"services"`
	Networks []GraphNetwork `json:"networks"`
	Volumes  []GraphVolume  `json:"volumes"`
}

// GraphService is a service of the project.
type GraphService struct {
	Name  string `json:"name"`
	Image string `json:"image,omitempty"`
	// Build is true when the service builds its image.
	Build     bool              `json:"build,omitempty"`
	Profiles  []string          `json:"profiles,omitempty"`
	DependsOn []GraphDependency `json:"dependsOn"`
	// Networks are the keys of the project's networks the service joins.
	Networks []string     `json:"networks"`
	Mounts   []GraphMount `json:"mounts"`
	Ports    []string     `json:"ports,omitempty"`
}

// GraphDependency is a depends_on entry.
type GraphDependency struct {
	Service string `json:"service"`
	// Condition is service_started, service_healthy or service_completed_successfully.
	Condition string `json:"condition"`
	Required  bool   `json:"required"`
}

// GraphMount is a volume or bind mount of a service.
type GraphMount struct {
	// Type is volume, bind or tmpfs.
	Type string `json:"type"`
	// Source is the project's volume key for a volume, the host path for a bind.
	Source   string `json:"source,omitempty"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"readOnly,omitempty"`
}

// GraphNetwork is a network of the project by its key, with the name it has on the host.
type GraphNetwork struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	External bool   `json:"external,omitempty"`
}

// GraphVolume is a named volume of the project by its key, with its name on the host.
type GraphVolume struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	External bool   `json:"external,omitempty"`
}

// Graph loads a project like Services and describes how its services relate; services of
// every profile are included.
func (cc clientCompose) Graph(ctx context.Context, _, project, dir, file string) (StackGraph, error) {
	if err := identifiers.ValidateDockerCompat(project); err != nil {
		return StackGraph{}, fmt.Errorf("%w: project name: %w", errdefs.ErrInvalidArgument, err)
	}
	vars, err := cc.c.composeVars(ctx, project)
	if err != nil {
		return StackGraph{}, err
	}
	p, err := loadProject(ctx, project, dir, file, withVars(vars))
	if err != nil {
		return StackGraph{}, err
	}
	return ProjectGraph(p), nil
}

// ProjectGraph describes a loaded project, in name order.
func ProjectGraph(p *types.Project) StackGraph {
	g := StackGraph{Services: []GraphService{}, Networks: []GraphNetwork{}, Volumes: []GraphVolume{}}
	services := map[string]types.ServiceConfig{}
	for name, s := range p.Services {
		services[name] = s
	}
	for name, s := range p.DisabledServices {
		services[name] = s
	}
	for _, name := range sortedKeys(services) {
		s := services[name]
		gs := GraphService{
			Name: name, Image: s.Image, Build: s.Build != nil, Profiles: s.Profiles,
			DependsOn: []GraphDependency{}, Networks: []string{}, Mounts: []GraphMount{},
		}
		for _, dep := range sortedKeys(s.DependsOn) {
			d := s.DependsOn[dep]
			gs.DependsOn = append(gs.DependsOn, GraphDependency{Service: dep, Condition: d.Condition, Required: d.Required})
		}
		gs.Networks = append(gs.Networks, sortedKeys(s.Networks)...)
		for _, v := range s.Volumes {
			gs.Mounts = append(gs.Mounts, GraphMount{Type: v.Type, Source: v.Source, Target: v.Target, ReadOnly: v.ReadOnly})
		}
		for _, port := range s.Ports {
			if port.Published != "" {
				gs.Ports = append(gs.Ports, fmt.Sprintf("%s:%d/%s", port.Published, port.Target, port.Protocol))
			}
		}
		g.Services = append(g.Services, gs)
	}
	for _, key := range sortedKeys(p.Networks) {
		n := p.Networks[key]
		g.Networks = append(g.Networks, GraphNetwork{Key: key, Name: n.Name, External: bool(n.External)})
	}
	for _, key := range sortedKeys(p.Volumes) {
		v := p.Volumes[key]
		g.Volumes = append(g.Volumes, GraphVolume{Key: key, Name: v.Name, External: bool(v.External)})
	}
	return g
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
